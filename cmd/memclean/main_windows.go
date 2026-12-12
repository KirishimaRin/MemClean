//go:build windows

//go:generate go run gen_rsrc.go

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
	"memclean/internal/backend/service"
	"memclean/internal/backend/system"
	"memclean/internal/ui"
)

// version can be overridden at link time via -ldflags "-X main.version=1.0.0".
var version = "0.1.0"

func main() {
	dataDir := flag.String("data-dir", "", "directory for MemClean config and history (defaults to %LOCALAPPDATA%\\MemClean)")
	noSingle := flag.Bool("no-single-instance", false, "skip single-instance guard (for isolated dev/test runs)")
	waitPID := flag.Int("wait-pid", 0, "wait for the given parent PID to exit before acquiring single-instance locks (used during UAC elevation handoff)")
	fromTask := flag.Bool(system.ScheduledTaskFlag, false, "launched by Windows Task Scheduler")
	trayDestroyDelay := flag.Duration("tray-destroy-delay", 0, "override hidden-window teardown delay in tray mode (e.g. 0s disables, 30s enables; omit to follow UI setting)")
	flag.Parse()

	trayDelaySet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "tray-destroy-delay" {
			trayDelaySet = true
		}
	})

	// Complete elevation handoff BEFORE acquiring MyGo single-instance lock,
	// backend session mutex, or opening the store (per docs/backend-api.md).
	var handoffErr error
	switch {
	case *waitPID < 0 || uint64(*waitPID) > 1<<32-1:
		handoffErr = fmt.Errorf("invalid -wait-pid %d", *waitPID)
	case *waitPID > 0:
		handoffErr = system.WaitForProcessExit(uint32(*waitPID), 15*time.Second)
	default:
		handoffErr = system.WaitForScheduledHandoff(15 * time.Second)
	}
	if handoffErr != nil {
		if *fromTask {
			// Task-launched receiver fails silently with stderr diagnostic (no modal popup).
			_, _ = fmt.Fprintln(os.Stderr, "MemClean scheduled handoff failed:", handoffErr)
			os.Exit(1)
		}
		fatalStartup("MemClean restart failed", handoffErr)
	}

	mygo.App.SetName("MemClean")
	mygo.App.SetVersion(version)

	var uiApp *ui.App
	if !*noSingle {
		// Claim MyGo's single-instance lock first so a second launch wakes the
		// existing window seamlessly via OnSecondInstance.
		if !mygo.App.RequestSingleInstanceLock() {
			return
		}
		mygo.App.OnSecondInstance(func(_ []string, _ string) {
			if uiApp != nil {
				uiApp.ShowMainWindow()
			}
		})
	}

	// Acquire the backend's user-session mutex to protect config/history writes
	// across standard and elevated launches sharing the same store directory.
	inst, err := service.AcquireInstance()
	if err != nil {
		if isAlreadyRunningError(err) {
			return
		}
		fatalStartup("Failed to acquire instance lock", err)
	}

	// Attempt silent portable Skip-UAC elevation BEFORE opening config/history
	// or initializing the UI/scheduler (per docs/backend-api.md).
	startupTaskMismatch := false
	if !*noSingle && *waitPID == 0 && os.Getenv("MYGO_GENERATE") == "" {
		handedOff, diagnostic := service.TryAutoElevateScheduled(
			context.Background(), *dataDir, *fromTask,
		)
		if handedOff {
			_ = inst.Close()
			return
		}
		if diagnostic != nil {
			if errors.Is(diagnostic, system.ErrTaskMismatch) {
				startupTaskMismatch = true
			}
			_, _ = fmt.Fprintln(os.Stderr, "MemClean scheduled startup:", diagnostic)
		}
	}

	backendSvc, err := service.Open(*dataDir)
	if err != nil {
		_ = inst.Close()
		fatalStartup("Failed to open MemClean data store", err)
	}

	adapter, err := newBackendAdapter(*dataDir, backendSvc, inst)
	if err != nil {
		service.Close(backendSvc)
		_ = inst.Close()
		fatalStartup("Failed to initialize backend adapter", err)
	}
	defer adapter.Shutdown()

	opts := ui.AppOptions{
		Version: version,
		// Backend scheduler owns threshold/interval automatic cleaning.
		ExternalScheduler: true,
		// main() already acquired RequestSingleInstanceLock() above.
		DisableSingleInstance: true,
		StartupTaskMismatch:   startupTaskMismatch,
		OnReady: func(app *ui.App) {
			adapter.StartEventBridge(app)
		},
		OnShutdown: func() {
			// Unsubscribe without blocking the UI main thread; defer adapter.Shutdown()
			// drains the bridge goroutine, closes BackendService, and releases the mutex
			// cleanly once mygo.App.Run() returns.
			adapter.StopBridge()
		},
	}
	if trayDelaySet {
		opts.TrayDestroyOverride = true
		if *trayDestroyDelay <= 0 {
			opts.DisableTrayDestroy = true
		} else {
			opts.TrayDestroyDelay = *trayDestroyDelay
		}
	}
	uiApp = ui.NewApp(adapter, opts)
	adapter.onElevatedRelaunch = uiApp.Quit

	if err := uiApp.Run(); err != nil {
		fatalStartup("MemClean exited with error", err)
	}
}

func fatalStartup(title string, err error) {
	if errors.Is(err, service.ErrClosed) {
		os.Exit(0)
	}
	msg := fmt.Sprintf("%s:\n\n%v", title, err)
	_, _ = fmt.Fprintf(os.Stderr, "%s: %v\n", title, err)
	if titlePtr, e1 := windows.UTF16PtrFromString("MemClean — " + title); e1 == nil {
		if msgPtr, e2 := windows.UTF16PtrFromString(msg); e2 == nil {
			_, _ = windows.MessageBox(0, msgPtr, titlePtr, windows.MB_OK|windows.MB_ICONERROR)
		}
	}
	os.Exit(1)
}
