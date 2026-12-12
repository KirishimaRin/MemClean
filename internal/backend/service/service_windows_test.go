package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
	"memclean/internal/backend/memory"
	"memclean/internal/backend/scheduler"
	"memclean/internal/backend/store"
	"memclean/internal/backend/system"
)

func openTest(t *testing.T, sample func() (memory.Stats, error), apply func(memory.Region) error) *BackendService {
	t.Helper()
	s, err := openWith(t.TempDir(), sample, apply)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Close(s) })
	return s
}

func TestCleanBatchAndIsolation(t *testing.T) {
	var calls int
	var visited memory.Region
	s := openTest(t, func() (memory.Stats, error) {
		calls++
		return memory.Stats{Physical: memory.Usage{Available: uint64(1024 * calls)}}, nil
	}, func(r memory.Region) error {
		if r&visited != 0 {
			t.Fatalf("duplicate region %#x", r)
		}
		visited |= r
		switch r {
		case memory.RegistryCache:
			return memory.ErrUnsupported
		case memory.WorkingSet:
			return windows.ERROR_NOT_ALL_ASSIGNED
		case memory.ModifiedFileCache:
			return errors.New("disk offline")
		default:
			return nil
		}
	})
	ch, off := Subscribe(s)
	defer off()
	ch2, off2 := Subscribe(s)
	defer off2()
	for _, bad := range []uint32{0, 256, 257} {
		if _, err := s.Clean(context.Background(), bad); err == nil {
			t.Fatalf("accepted mask %d", bad)
		}
	}
	rep, err := s.Clean(context.Background(), uint32(memory.All))
	if err != nil || !rep.HistorySaved || rep.Warning != "" {
		t.Fatalf("clean: %+v %v", rep, err)
	}
	result := rep.Result
	if visited != memory.All || calls != 2 || len(result.Items) != 8 || result.FreedBytes != 1024 {
		t.Fatalf("batch: %+v", result)
	}
	want := map[memory.Region]string{memory.RegistryCache: "unsupported", memory.WorkingSet: "denied", memory.ModifiedFileCache: "failed"}
	for _, item := range result.Items {
		status := want[item.Region]
		if status == "" {
			status = "ok"
		}
		if item.Status != status || (item.Error == "") != (status == "ok") {
			t.Fatalf("%+v", item)
		}
	}
	msg := <-ch
	if msg.Kind != "clean" || msg.Sequence != 1 {
		t.Fatalf("%+v", msg)
	}
	msg.Report.Result.Items[0].Status = "changed"
	result.Items[0].Status = "changed"
	if s.History(1)[0].Items[0].Status != "denied" || (<-ch2).Report.Result.Items[0].Status != "denied" {
		t.Fatal("result alias")
	}
}

func TestPermissionReport(t *testing.T) {
	for _, tc := range []struct {
		name     string
		elevated bool
		queryErr error
		want     []string
	}{
		{"standard", false, nil, []string{ReasonAdminRequired, ReasonAdminRequired}},
		{"restricted administrator", true, nil, []string{ReasonPrivilegeNotHeld, ReasonAccessDenied}},
		{"unknown elevation", false, errors.New("token query failed"), []string{ReasonPrivilegeNotHeld, ReasonAccessDenied}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var queries, samples int
			s := openTest(t, func() (memory.Stats, error) {
				samples++
				return memory.Stats{Physical: memory.Usage{Available: uint64(100 * samples)}}, nil
			}, func(r memory.Region) error {
				if r == memory.WorkingSet {
					return fmt.Errorf("enable SeProfileSingleProcessPrivilege: %w", windows.ERROR_NOT_ALL_ASSIGNED)
				}
				return errors.Join(errors.New("volume details"), windows.STATUS_ACCESS_DENIED)
			})
			s.elevated = func() (bool, error) {
				queries++
				return tc.elevated, tc.queryErr
			}
			ch, off := Subscribe(s)
			defer off()
			rep, err := s.Clean(context.Background(), uint32(memory.WorkingSet|memory.ModifiedFileCache))
			if err != nil || !rep.HistorySaved || queries != 1 || rep.Result.FreedBytes != 0 ||
				rep.RequiresElevation != (tc.name == "standard") || (rep.Warning != "") != (tc.queryErr != nil) {
				t.Fatalf("report %+v, queries=%d err=%v", rep, queries, err)
			}
			event := <-ch
			if event.Report == nil || event.Report.RequiresElevation != rep.RequiresElevation {
				t.Fatalf("inconsistent event: %+v", event)
			}
			for _, result := range []store.CleanResult{rep.Result, event.Report.Result, s.History(1)[0]} {
				if len(result.Items) != len(tc.want) {
					t.Fatalf("items: %+v", result.Items)
				}
				for i, item := range result.Items {
					if item.Status != "denied" || item.Error != tc.want[i] {
						t.Fatalf("denial reason: %+v", item)
					}
				}
			}
			for _, file := range []string{"history.json", "clean.jsonl"} {
				raw, err := os.ReadFile(filepath.Join(s.dataDir, file))
				if err != nil || strings.Contains(string(raw), "SeProfile") || !strings.Contains(string(raw), tc.want[0]) {
					t.Fatalf("%s: %s %v", file, raw, err)
				}
			}
		})
	}
}

func TestLegacyDenialHistory(t *testing.T) {
	s := openTest(t, memory.Snapshot, func(memory.Region) error { return nil })
	old := store.CleanResult{StartedAt: time.Now(), Regions: memory.WorkingSet, Items: []store.RegionResult{
		{Region: memory.WorkingSet, Status: "denied", Error: "enable SeProfileSingleProcessPrivilege: old native error"},
	}}
	if err := s.store.Record(old); err != nil {
		t.Fatal(err)
	}
	if got := s.History(1)[0].Items[0].Error; got != ReasonAccessDenied {
		t.Fatalf("raw permission details returned: %q", got)
	}
	if got := s.store.History(1)[0].Items[0].Error; got != old.Items[0].Error {
		t.Fatalf("modified stored history: %q", got)
	}
}

func TestRealTokenWorkingSetDenial(t *testing.T) {
	// Exercise the production path only when the real token lacks the right.
	// A token with that privilege must never trigger actual cleanup in tests.
	elevated, err := system.IsElevated()
	if err != nil {
		t.Fatal(err)
	}
	err = system.WithPrivileges(memory.Privileges(memory.WorkingSet), func() error { return nil })
	if err == nil || elevated {
		t.Skip("requires a standard token without the working-set privilege")
	}
	if !errors.Is(err, windows.ERROR_NOT_ALL_ASSIGNED) {
		t.Fatal(err)
	}
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer Close(s)
	rep, err := s.Clean(context.Background(), uint32(memory.WorkingSet))
	if err != nil || !rep.RequiresElevation || rep.Result.Items[0].Status != "denied" ||
		rep.Result.Items[0].Error != ReasonAdminRequired || rep.Result.FreedBytes != 0 {
		t.Fatalf("standard token: %+v %v", rep, err)
	}
}

func TestRelaunchContractAndTaskQueue(t *testing.T) {
	s := openTest(t, memory.Snapshot, func(memory.Region) error { return nil })
	prefix := []string{"-wait-pid", strconv.Itoa(os.Getpid())}
	if got := (&BackendService{}).relaunchArgs(); !slices.Equal(got, prefix) {
		t.Fatalf("default launch: %q", got)
	}
	if got := s.relaunchArgs(); !slices.Equal(got, append(prefix, "-data-dir", s.dataDir)) || !filepath.IsAbs(s.dataDir) {
		t.Fatalf("custom launch: %q", got)
	}
	if err := s.RunScheduled(context.Background()); err == nil {
		t.Fatal("scheduled task would lose the custom directory")
	}
	s.elevated = func() (bool, error) { return true, nil }
	if err := RequestElevation(context.Background(), s); !errors.Is(err, ErrAlreadyElevated) {
		t.Fatalf("already elevated: %v", err)
	}
	if err := s.enterTask(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := s.RunScheduled(ctx)
	s.leaveTask()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timed out in task queue: %v", err)
	}
	Close(s)
	if err := s.RelaunchElevated(); !errors.Is(err, ErrClosed) {
		t.Fatalf("relaunch on closed service: %v", err)
	}
	if err := s.RunScheduled(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("scheduled launch on closed service: %v", err)
	}
}

func TestScheduledFallback(t *testing.T) {
	for _, tc := range []struct {
		name      string
		scheduled error
		runas     error
		cancel    bool
		wantRunas bool
		want      error
	}{
		{"started", nil, nil, false, false, nil},
		{"no task", system.ErrTaskNotConfigured, nil, false, true, nil},
		{"internal timeout", context.DeadlineExceeded, nil, false, true, nil},
		{"user canceled", system.ErrTaskNotConfigured, system.ErrElevationCanceled, false, true, windows.ERROR_CANCELLED},
		{"both failed", windows.ERROR_ACCESS_DENIED, windows.ERROR_FILE_NOT_FOUND, false, true, windows.ERROR_FILE_NOT_FOUND},
		{"caller canceled", context.Canceled, nil, true, false, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var ran bool
			err := launchElevated(ctx, func(context.Context) error {
				if tc.cancel {
					cancel()
				}
				return tc.scheduled
			}, func() error {
				ran = true
				return tc.runas
			})
			if ran != tc.wantRunas || !errors.Is(err, tc.want) {
				t.Fatalf("runas=%v err=%v", ran, err)
			}
			if tc.name == "both failed" && !errors.Is(err, tc.scheduled) {
				t.Errorf("lost scheduler failure: %v", err)
			}
		})
	}
}

func TestCleanBusyCancellationAndSampleError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	s := openTest(t, func() (memory.Stats, error) { return memory.Stats{}, errors.New("sample unavailable") }, func(r memory.Region) error {
		close(started)
		<-release
		return nil
	})
	done := make(chan CleanReport, 1)
	go func() { r, _ := s.Clean(ctx, uint32(memory.WorkingSet|memory.RegistryCache)); done <- r }()
	<-started
	_, err := s.Clean(context.Background(), 1)
	cancel()
	close(release)
	r := <-done
	if !errors.Is(err, scheduler.ErrBusy) {
		t.Fatalf("overlap: %v", err)
	}
	if !r.HistorySaved || r.Result.BeforeError == "" || r.Result.AfterError == "" || r.Result.FreedBytes != 0 || r.Result.Items[1].Status != "canceled" {
		t.Fatalf("%+v", r)
	}
	if _, err = s.Clean(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestHotConfigAutoEventAndClose(t *testing.T) {
	s := openTest(t, func() (memory.Stats, error) { return memory.Stats{Physical: memory.Usage{Percent: 95}}, nil }, func(memory.Region) error { return nil })
	ch, cancel := Subscribe(s)
	cfg := s.Config()
	cfg.Regions = memory.StandbyList
	cfg.Auto.PauseOnFullscreen = false // independent of the test desktop
	cfg.Auto.ThresholdEnabled = true
	if err := s.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case e := <-ch:
			if e.Kind == "clean" {
				if e.Report.Result.Trigger != "threshold" || e.Report.Result.Regions != memory.StandbyList {
					t.Fatalf("%+v", e)
				}
				goto shutdown
			}
		case <-timer.C:
			t.Fatal("auto cleanup timed out")
		}
	}
shutdown:
	Close(s)
	cancel()
	cancel()
	if _, ok := <-ch; ok {
		t.Fatal("subscriber still active")
	}
	if _, err := s.Clean(context.Background(), 1); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := s.Snapshot(); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestSlowSubscriberAndPersistenceWarning(t *testing.T) {
	dir := t.TempDir()
	s, err := openWith(dir, func() (memory.Stats, error) { return memory.Stats{}, nil }, func(memory.Region) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer Close(s)
	ch, off := Subscribe(s)
	defer off()
	for i := 0; i < 40; i++ {
		s.events.publish(Event{Kind: "config"})
	}
	if first := <-ch; first.Sequence != 9 {
		t.Fatalf("oldest retained: %d", first.Sequence)
	}
	if err := os.Mkdir(filepath.Join(dir, "history.json"), 0700); err != nil {
		t.Fatal(err)
	}
	r, err := s.Clean(context.Background(), 1)
	if err != nil || r.HistorySaved || r.Warning == "" || len(r.Result.Items) != 1 || len(s.History(0)) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
}

var bindOnce sync.Once

func TestMyGoBinding(t *testing.T) {
	bindOnce.Do(func() { mygo.Bind(&BackendService{}) })
	client, err := mygo.GenerateTypeScript()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"BackendService", "BackendService.Clean", "BackendService.Watch", "BackendService.Snapshot",
		"BackendService.ReadStartup", "BackendService.RefreshStartup", "BackendService.ConfigureStartup",
		"BackendService.PauseAutoClean", "BackendService.ResumeAutoClean", "BackendService.AutoCleanStatus",
		"BackendService.TopProcesses", "BackendService.DataDir", "BackendService.RecoveryNotices", "BackendService.ClearHistory",
		"outcome", "autoReason", "pauseOnFullscreen", "permissionPaused", "fullscreenSuppressed", "pausedUntil",
		"systemWorkingSet", "currentBytes", "peakBytes", "workingSetBytes", "privateBytes", "backupPath",
		"requiresElevation", "historySaved", "beforeError", "freedBytes"} {
		if !strings.Contains(string(client), name) {
			t.Errorf("missing binding %s", name)
		}
	}
}
