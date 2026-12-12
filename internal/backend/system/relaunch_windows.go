package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ErrElevationCanceled also matches windows.ERROR_CANCELLED via errors.Is.
var ErrElevationCanceled = fmt.Errorf("UAC canceled: %w", windows.ERROR_CANCELLED)

var shellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// SHELLEXECUTEINFOW (shellapi.h). Icon and Monitor occupy the same union.
type shellExecuteInfo struct {
	Size, Mask                        uint32
	Window                            windows.HWND
	Verb, File, Parameters, Directory *uint16
	Show                              int32
	Instance, IDList, Class, ClassKey uintptr
	HotKey                            uint32
	Icon                              uintptr
	Process                           windows.Handle
}

func elevationRequest(exe string, args []string) (*shellExecuteInfo, error) {
	if !filepath.IsAbs(exe) {
		return nil, errors.New("runas requires an absolute executable path")
	}
	const (
		seeMaskNoCloseProcess = 0x40
		seeMaskNoAsync        = 0x100
		seeMaskFlagNoUI       = 0x400 // suppress Shell error dialogs, not consent
	)
	info := &shellExecuteInfo{
		Size: uint32(unsafe.Sizeof(shellExecuteInfo{})),
		Mask: seeMaskNoCloseProcess | seeMaskNoAsync | seeMaskFlagNoUI,
		Verb: windows.StringToUTF16Ptr("runas"),
		Show: windows.SW_SHOWNORMAL,
	}
	var err error
	if info.File, err = windows.UTF16PtrFromString(exe); err != nil {
		return nil, fmt.Errorf("runas executable: %w", err)
	}
	if info.Directory, err = windows.UTF16PtrFromString(filepath.Dir(exe)); err != nil {
		return nil, fmt.Errorf("runas working directory: %w", err)
	}
	if len(args) != 0 {
		// lpParameters excludes argv[0]. Escape even the first argument as data.
		escaped := make([]string, len(args))
		for i, arg := range args {
			escaped[i] = windows.EscapeArg(arg)
		}
		if info.Parameters, err = windows.UTF16PtrFromString(strings.Join(escaped, " ")); err != nil {
			return nil, fmt.Errorf("runas parameters: %w", err)
		}
	}
	return info, nil
}

// RelaunchElevated launches the current executable. Only the native host may
// supply trusted argv entries. It retains its locks and decides when to quit.
func RelaunchElevated(args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable for runas: %w", err)
	}
	info, err := elevationRequest(exe, args)
	if err != nil {
		return err
	}
	return executeShell(info)
}

func executeShell(info *shellExecuteInfo) error {
	if err := shellExecuteEx.Find(); err != nil {
		return fmt.Errorf("resolve ShellExecuteExW: %w", err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// CoInitializeEx returns S_FALSE (1) for an existing STA, which also
	// requires a matching CoUninitialize on this same thread.
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	if err != nil && !errors.Is(err, windows.Errno(1)) {
		return fmt.Errorf("initialize COM for runas: %w", err)
	}
	defer windows.CoUninitialize()
	ok, _, last := shellExecuteEx.Call(uintptr(unsafe.Pointer(info)))
	return checkLaunch(info, ok, last)
}

func checkLaunch(info *shellExecuteInfo, ok uintptr, last error) error {
	if ok == 0 {
		if errors.Is(last, windows.ERROR_CANCELLED) {
			return ErrElevationCanceled
		}
		if last == nil || errors.Is(last, windows.ERROR_SUCCESS) {
			return fmt.Errorf("ShellExecuteExW(runas) failed without a Win32 error (hInstApp=%d)", info.Instance)
		}
		return fmt.Errorf("ShellExecuteExW(runas): %w", last)
	}
	if info.Process == 0 || info.Process == windows.InvalidHandle {
		return errors.New("ShellExecuteExW(runas) returned no process handle")
	}
	defer windows.CloseHandle(info.Process)
	// Never wait for the child's exit here. The child may be waiting for us.
	state, err := windows.WaitForSingleObject(info.Process, 0)
	if err != nil {
		return fmt.Errorf("check elevated process: %w", err)
	}
	switch state {
	case uint32(windows.WAIT_TIMEOUT):
		return nil
	case windows.WAIT_OBJECT_0:
		var code uint32
		if err := windows.GetExitCodeProcess(info.Process, &code); err != nil {
			return fmt.Errorf("read elevated process exit code: %w", err)
		}
		return fmt.Errorf("elevated process exited during startup (code %d)", code)
	default:
		return fmt.Errorf("unexpected elevated process wait result %#x", state)
	}
}

// WaitForProcessExit is called by the replacement *before* either instance
// lock or the store is opened. It never terminates or alters the old process.
func WaitForProcessExit(pid uint32, timeout time.Duration) error {
	return waitForProcessExit(pid, timeout, nil)
}

func waitForProcessExit(pid uint32, timeout time.Duration, ready func() error) error {
	if pid == 0 || pid == windows.GetCurrentProcessId() {
		return fmt.Errorf("invalid handoff PID %d", pid)
	}
	if timeout <= 0 || timeout >= time.Duration(windows.INFINITE)*time.Millisecond {
		return fmt.Errorf("invalid handoff timeout %s", timeout)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil // The old process already exited.
	}
	if err != nil {
		return fmt.Errorf("open previous instance %d: %w", pid, err)
	}
	defer windows.CloseHandle(h)
	if ready != nil {
		if err := ready(); err != nil {
			return err
		}
	}
	ms := uint32((timeout + time.Millisecond - 1) / time.Millisecond)
	state, err := windows.WaitForSingleObject(h, ms)
	if err != nil {
		return fmt.Errorf("wait for previous instance %d: %w", pid, err)
	}
	switch state {
	case windows.WAIT_OBJECT_0:
		return nil
	case uint32(windows.WAIT_TIMEOUT):
		return fmt.Errorf("previous instance %d still running after %s: %w", pid, timeout, windows.WAIT_TIMEOUT)
	default:
		return fmt.Errorf("unexpected wait result %#x for previous instance %d", state, pid)
	}
}
