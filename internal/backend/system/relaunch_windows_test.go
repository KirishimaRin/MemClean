package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestElevationRequest(t *testing.T) {
	const exe = `C:\Program Files\清理工具\MemClean.exe`
	size := uintptr(60)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		size = 112
	}
	for _, args := range [][]string{
		nil,
		{"-wait-pid", "4321", "-data-dir", `C:\Users\测试\App Data\`},
		{`a"b`, "", "a\tb", `quoted\"arg`, "&", "%TEMP%"},
	} {
		info, err := elevationRequest(exe, args)
		if err != nil {
			t.Fatal(err)
		}
		if uintptr(info.Size) != size || info.Mask&0x140 != 0x140 || info.Show != windows.SW_SHOWNORMAL ||
			windows.UTF16PtrToString(info.Verb) != "runas" || windows.UTF16PtrToString(info.File) != exe ||
			windows.UTF16PtrToString(info.Directory) != filepath.Dir(exe) {
			t.Fatalf("incorrect SHELLEXECUTEINFOW: %+v", info)
		}
		if args == nil {
			if info.Parameters != nil {
				t.Fatal("no-argument launch should use NULL lpParameters")
			}
			continue
		}
		cmd := windows.EscapeArg(exe) + " " + windows.UTF16PtrToString(info.Parameters)
		got, err := windows.DecomposeCommandLine(cmd)
		if err != nil || !slices.Equal(got, append([]string{exe}, args...)) {
			t.Fatalf("argv round trip: %q %v", got, err)
		}
	}
	for _, path := range []string{"", "relative.exe", exe + "\x00bad"} {
		if _, err := elevationRequest(path, nil); err == nil {
			t.Errorf("accepted invalid exe %q", path)
		}
	}
	if _, err := elevationRequest(exe, []string{"bad\x00arg"}); err == nil {
		t.Fatal("accepted embedded NUL")
	}
}

func TestLaunchErrors(t *testing.T) {
	info := &shellExecuteInfo{}
	cancel := checkLaunch(info, 0, windows.ERROR_CANCELLED)
	if !errors.Is(cancel, ErrElevationCanceled) || !errors.Is(cancel, windows.ERROR_CANCELLED) {
		t.Fatalf("cancel lost: %v", cancel)
	}
	for _, last := range []error{windows.ERROR_ACCESS_DENIED, windows.ERROR_FILE_NOT_FOUND} {
		if err := checkLaunch(info, 0, last); !errors.Is(err, last) || errors.Is(err, ErrElevationCanceled) {
			t.Fatalf("launch failure: %v", err)
		}
	}
	if checkLaunch(info, 0, windows.ERROR_SUCCESS) == nil || checkLaunch(info, 1, nil) == nil {
		t.Fatal("accepted missing process or missing last error")
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, windows.GetCurrentProcessId())
	if err != nil {
		t.Fatal(err)
	}
	// GetLastError only describes failures. A successful call may leave it stale.
	if err := checkLaunch(&shellExecuteInfo{Process: h}, 1, windows.ERROR_CANCELLED); err != nil {
		t.Fatalf("live child: %v", err)
	}
}

// Exercise the real COM/Shell ABI and GetLastError without showing a UAC
// prompt or starting an application.
func TestShellExecuteMissingFile(t *testing.T) {
	info, err := elevationRequest(filepath.Join(t.TempDir(), "不存在 missing.exe"), nil)
	if err != nil {
		t.Fatal(err)
	}
	info.Verb = windows.StringToUTF16Ptr("open")
	info.Show = windows.SW_HIDE
	if err := executeShell(info); !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		t.Fatalf("missing executable: %v", err)
	}
}

// The subprocess stands in for the outgoing instance. Use a test-only pipe
// with the current user's default ACL so no UAC prompt or task is needed.
func TestScheduledHandoff(t *testing.T) {
	const key = "MEMCLEAN_HANDOFF_TEST_PIPE"
	if name := os.Getenv(key); name != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := launchAndWait(ctx, windows.StringToUTF16Ptr(name), nil, func() error {
			_, err := os.Stdout.Write([]byte{'!'})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	}

	name := fmt.Sprintf(`\\.\pipe\MemClean.Test.%d`, os.Getpid())
	ptr := windows.StringToUTF16Ptr(name)
	if err := joinScheduled(ptr, time.Second); err != nil {
		t.Fatalf("ordinary startup: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestScheduledHandoff$")
	cmd.Env = append(os.Environ(), key+"="+name)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var ready [1]byte
	if _, err := io.ReadFull(stdout, ready[:]); err != nil || ready[0] != '!' {
		rest, _ := io.ReadAll(stdout)
		cmd.Wait()
		t.Fatalf("open test pipe: %v %s%s", err, ready, rest)
	}
	pid := uint32(cmd.Process.Pid)
	if err := WaitForProcessExit(pid, time.Millisecond); !errors.Is(err, windows.WAIT_TIMEOUT) {
		t.Errorf("expected handoff timeout, got %v", err)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := joinScheduled(ptr, 8*time.Second); err != nil {
		t.Errorf("wait for outgoing instance: %v", err)
	}
	if err := checkLaunch(&shellExecuteInfo{Process: h}, 1, nil); err == nil {
		t.Error("accepted an already exited child")
	}
	rest, _ := io.ReadAll(stdout)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("outgoing instance: %v %s %s", err, rest, &stderr)
	}
	if err := WaitForProcessExit(pid, time.Second); err != nil {
		t.Fatalf("already exited: %v", err)
	}
}

func TestHandoffFailures(t *testing.T) {
	for _, pid := range []uint32{0, windows.GetCurrentProcessId()} {
		if err := WaitForProcessExit(pid, time.Second); err == nil {
			t.Errorf("accepted invalid PID %d", pid)
		}
	}
	if err := WaitForProcessExit(123, 0); err == nil {
		t.Error("accepted unbounded wait")
	}
	name := windows.StringToUTF16Ptr(fmt.Sprintf(`\\.\pipe\MemClean.Test.Failure.%d`, os.Getpid()))
	refused := errors.New("task refused")
	if err := startScheduled(context.Background(), name, func() error { return refused }); !errors.Is(err, refused) {
		t.Fatalf("lost launch error: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := startScheduled(ctx, name, func() error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("scheduler success without a child: %v", err)
	}
	if err := RunScheduled(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled scheduler: %v", err)
	}
}
