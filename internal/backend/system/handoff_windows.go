package system

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A registered high task must never expand caller-supplied arguments. A
// one-shot local pipe gives the replacement the kernel-reported old PID.
// The only data sent over it is a single acknowledgement, towards the old app.
func handoffName() (*uint16, error) {
	sid, err := userSID()
	if err != nil {
		return nil, err
	}
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return nil, err
	}
	return windows.UTF16PtrFromString(fmt.Sprintf(`\\.\pipe\MemClean.Handoff.%d.%s`, session, sid))
}

func startScheduled(ctx context.Context, name *uint16, launch func() error) error {
	// Only an administrator or SYSTEM may acknowledge an elevated launch.
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;GA;;;BA)")
	if err != nil {
		return fmt.Errorf("secure scheduled handoff: %w", err)
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	return launchAndWait(ctx, name, &sa, launch)
}

func launchAndWait(ctx context.Context, name *uint16, sa *windows.SecurityAttributes, launch func() error) error {
	pipe, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_INBOUND|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_REJECT_REMOTE_CLIENTS|windows.PIPE_NOWAIT, 1, 0, 1, 0, sa)
	if err != nil {
		return fmt.Errorf("prepare scheduled handoff: %w", err)
	}
	defer windows.CloseHandle(pipe)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := launch(); err != nil {
		return fmt.Errorf("launch scheduled instance: %w", err)
	}
	return waitForAck(ctx, pipe)
}

func waitForAck(ctx context.Context, pipe windows.Handle) error {
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		var ack [1]byte
		var n uint32
		err := windows.ReadFile(pipe, ack[:], &n, nil)
		switch {
		case err == nil && n == 1 && ack[0] == 1:
			return nil
		case errors.Is(err, windows.ERROR_PIPE_LISTENING), errors.Is(err, windows.ERROR_NO_DATA):
			// Waiting for the child to connect or to open the old process.
		case err != nil:
			return fmt.Errorf("read scheduled handoff: %w", err)
		default:
			return errors.New("invalid scheduled handoff acknowledgement")
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("scheduled instance did not acknowledge startup: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

// WaitForScheduledHandoff runs before MyGo's lock on launches without
// -wait-pid. Ordinary launches and logon tasks have no outstanding handoff.
func WaitForScheduledHandoff(timeout time.Duration) error {
	elevated, err := IsElevated()
	if err != nil || !elevated {
		return err
	}
	name, err := handoffName()
	if err != nil {
		return fmt.Errorf("identify scheduled handoff: %w", err)
	}
	return joinScheduled(name, timeout)
}

func joinScheduled(name *uint16, timeout time.Duration) error {
	pipe, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.SECURITY_SQOS_PRESENT|windows.SECURITY_ANONYMOUS, 0)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("connect to scheduled handoff: %w", err)
	}
	defer windows.CloseHandle(pipe)
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(pipe, &pid); err != nil {
		return fmt.Errorf("identify previous instance: %w", err)
	}
	return waitForProcessExit(pid, timeout, func() error {
		var n uint32
		if err := windows.WriteFile(pipe, []byte{1}, &n, nil); err != nil {
			return fmt.Errorf("acknowledge scheduled handoff: %w", err)
		}
		if n != 1 {
			return errors.New("incomplete scheduled handoff acknowledgement")
		}
		return nil
	})
}
