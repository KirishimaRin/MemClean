package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"memclean/internal/backend/memory"
	"memclean/internal/backend/store"
	"memclean/internal/backend/system"
)

// Isolate the default directory as well as any explicit data directory.
// No test in this file registers or executes a Windows task.
func autoTestService(t *testing.T) (*BackendService, string) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s, err := openWith("", memory.Snapshot, func(memory.Region) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Close(s) })
	s.startup.configure = func(context.Context, bool, bool) error { return nil }
	dir, err := store.DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func assertHint(t *testing.T, dir string, want bool) {
	t.Helper()
	got, err := store.HasSkipUACHint(dir)
	if err != nil || got != want {
		t.Fatalf("startup hint = %v, %v, want %v", got, err, want)
	}
}

func TestConfigureStartupHintCommit(t *testing.T) {
	s, dir := autoTestService(t)
	assertHint(t, dir, false)
	stale := s.Config()
	if err := s.ConfigureStartup(t.Context(), system.StartupOptions{SkipUAC: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateConfig(stale); err != nil {
		t.Fatal(err)
	}
	assertHint(t, dir, true)
	configure := s.startup.configure
	denied := errors.New("not authorized")
	s.startup.configure = func(context.Context, bool, bool) error { return denied }
	if err := s.ConfigureStartup(t.Context(), system.StartupOptions{}); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	assertHint(t, dir, true)
	s.startup.configure = configure
	if err := s.ConfigureStartup(t.Context(), system.StartupOptions{AutoStart: true}); err != nil {
		t.Fatal(err)
	}
	assertHint(t, dir, false)
	if err := s.ConfigureStartup(t.Context(), system.StartupOptions{}); err != nil {
		t.Fatal(err)
	}
	assertHint(t, dir, false)
}

func TestStartupHintWriteFailureReportsCommittedTask(t *testing.T) {
	s, dir := autoTestService(t)
	if err := os.Mkdir(filepath.Join(dir, "skip-uac.json"), 0700); err != nil {
		t.Fatal(err)
	}
	want := system.StartupOptions{SkipUAC: true}
	if err := s.ConfigureStartup(t.Context(), want); !errors.Is(err, ErrStartupHintWrite) {
		t.Fatalf("partial write: %v", err)
	}
	if got, err := s.ReadStartup(t.Context()); err != nil || got != want {
		t.Fatalf("committed state: %+v %v", got, err)
	}
	assertHint(t, dir, false)
}

func TestAutoElevationFastPaths(t *testing.T) {
	s, dir := autoTestService(t)
	noToken := func() (bool, error) { t.Fatal("unexpected token query"); return false, nil }
	noTask := func(context.Context) error { t.Fatal("unexpected task query/launch"); return nil }
	check := func(dataDir string, fromTask bool, token func() (bool, error)) {
		t.Helper()
		if ok, err := tryAutoElevate(t.Context(), dataDir, fromTask, token, noTask); ok || err != nil {
			t.Fatalf("fast path: %v %v", ok, err)
		}
	}
	check("", false, noToken)
	if err := os.WriteFile(filepath.Join(dir, "skip-uac.json"), []byte("false"), 0600); err != nil {
		t.Fatal(err)
	}
	check("", false, noToken)
	if err := s.ConfigureStartup(t.Context(), system.StartupOptions{SkipUAC: true}); err != nil {
		t.Fatal(err)
	}
	check("", true, noToken)
	check(t.TempDir(), false, noToken)
	check("", false, func() (bool, error) { return true, nil })
	assertHint(t, dir, true)
}

func TestAutoElevationHandoffAndRetry(t *testing.T) {
	s, dir := autoTestService(t)
	limited := func() (bool, error) { return false, nil }
	for _, cause := range []error{nil, system.ErrTaskNotConfigured, system.ErrTaskMismatch, context.DeadlineExceeded, errors.New("launch failed")} {
		if err := s.ConfigureStartup(t.Context(), system.StartupOptions{SkipUAC: true}); err != nil {
			t.Fatal(err)
		}
		calls := 0
		launch := func(ctx context.Context) error {
			calls++
			if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 5*time.Second {
				t.Fatal("unbounded launch")
			}
			return cause
		}
		ok, err := tryAutoElevate(t.Context(), "", false, limited, launch)
		if ok != (cause == nil) || !errors.Is(err, cause) || calls != 1 {
			t.Fatalf("cause %v: got %v, %v (%d calls)", cause, ok, err, calls)
		}
		assertHint(t, dir, ok)
		if !ok {
			if again, err := tryAutoElevate(t.Context(), "", false, limited, launch); again || err != nil || calls != 1 {
				t.Fatalf("retried stale task: %v, %v (%d calls)", again, err, calls)
			}
		}
	}
}

func TestAutoElevationCanceledBeforeLaunch(t *testing.T) {
	s, dir := autoTestService(t)
	if err := s.ConfigureStartup(t.Context(), system.StartupOptions{SkipUAC: true}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ok, err := tryAutoElevate(ctx, "", false, func() (bool, error) { return false, nil }, func(context.Context) error { t.Fatal("ran canceled request"); return nil })
	if ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v %v", ok, err)
	}
	assertHint(t, dir, true)
}

func BenchmarkAutoElevationDisabled(b *testing.B) {
	b.Setenv("LOCALAPPDATA", b.TempDir())
	dir, err := store.DefaultDir()
	if err != nil {
		b.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if ok, err := TryAutoElevateScheduled(b.Context(), "", false); ok || err != nil {
			b.Fatal(ok, err)
		}
	}
}
