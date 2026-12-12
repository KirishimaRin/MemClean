// Package system provides Windows desktop integration for MemClean.
package system

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IsElevated checks the effective elevation of the current process.
func IsElevated() (bool, error) {
	var elevated, returned uint32
	err := windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevation,
		(*byte)(unsafe.Pointer(&elevated)), 4, &returned)
	return elevated != 0, err
}

var (
	advapi32       = windows.NewLazySystemDLL("advapi32.dll")
	adjustToken    = advapi32.NewProc("AdjustTokenPrivileges")
	privilegeCheck = advapi32.NewProc("PrivilegeCheck")
)

func enable(token windows.Token, name string) error {
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	state := windows.Tokenprivileges{PrivilegeCount: 1}
	entry := &state.Privileges[0]
	if err := windows.LookupPrivilegeValue(nil, ptr, &entry.Luid); err != nil {
		return err
	}
	entry.Attributes = windows.SE_PRIVILEGE_ENABLED
	// AdjustTokenPrivileges may return TRUE and ERROR_NOT_ALL_ASSIGNED together.
	ok, _, last := adjustToken.Call(uintptr(token), 0, uintptr(unsafe.Pointer(&state)), 0, 0, 0)
	if ok == 0 || errors.Is(last, windows.ERROR_NOT_ALL_ASSIGNED) {
		return tokenError("AdjustTokenPrivileges", last)
	}
	// Check the actual impersonation token, including when the privilege was
	// already enabled. An elevated account can still be restricted by policy.
	required := struct { // PRIVILEGE_SET for one LUID
		Count, Control uint32
		Privilege      windows.LUIDAndAttributes
	}{Count: 1, Privilege: windows.LUIDAndAttributes{Luid: entry.Luid}}
	var enabled int32 // Win32 BOOL
	ok, _, last = privilegeCheck.Call(uintptr(token), uintptr(unsafe.Pointer(&required)), uintptr(unsafe.Pointer(&enabled)))
	if ok == 0 {
		return tokenError("PrivilegeCheck", last)
	}
	if enabled == 0 {
		return windows.ERROR_PRIVILEGE_NOT_HELD
	}
	return nil
}

func tokenError(op string, last error) error {
	if last == nil || errors.Is(last, windows.ERROR_SUCCESS) {
		return fmt.Errorf("%s failed without a Win32 error", op)
	}
	return fmt.Errorf("%s: %w", op, last)
}

// WithPrivileges runs a synchronous native operation on a dedicated OS thread.
// Its temporary impersonation token is discarded before returning. Goroutines
// launched by action do not inherit the privileges.
func WithPrivileges(names []string, action func() error) error {
	if action == nil {
		return errors.New("nil privileged operation")
	}
	if len(names) == 0 {
		return action()
	}
	var result error
	var panicked any
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { panicked = recover() }()
		runtime.LockOSThread()
		if err := windows.ImpersonateSelf(windows.SecurityImpersonation); err != nil {
			runtime.UnlockOSThread()
			result = err
			return
		}
		defer func() {
			if err := windows.RevertToSelf(); err != nil {
				// A locked goroutine exiting retires the thread and its token.
				result = errors.Join(result, fmt.Errorf("restore thread token: %w", err))
				return
			}
			runtime.UnlockOSThread()
		}()
		var token windows.Token
		result = windows.OpenThreadToken(windows.CurrentThread(),
			windows.TOKEN_QUERY|windows.TOKEN_ADJUST_PRIVILEGES, true, &token)
		if result != nil {
			return
		}
		defer token.Close()
		for _, name := range names {
			if err := enable(token, name); err != nil {
				result = fmt.Errorf("enable %s: %w", name, err)
				return
			}
		}
		result = action()
	}()
	<-done
	if panicked != nil {
		panic(panicked)
	}
	return result
}

// ErrAlreadyRunning means another instance holds the session-local user mutex.
var ErrAlreadyRunning = errors.New("MemClean is already running")

type Instance struct {
	mu     sync.Mutex
	handle windows.Handle
}

func userSID() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

func AcquireInstance() (*Instance, error) {
	sid, err := userSID()
	if err != nil {
		return nil, err
	}
	return acquireNamed(`Local\MemClean.Instance.`+sid, sid)
}

func acquireNamed(name, sid string) (*Instance, error) {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;GA;;;" + sid + ")")
	if err != nil {
		return nil, err
	}
	attrs := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	handle, err := windows.CreateMutexEx(&attrs, windows.StringToUTF16Ptr(name), 0, windows.SYNCHRONIZE)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(handle)
		return nil, ErrAlreadyRunning
	}
	if err != nil {
		return nil, err
	}
	return &Instance{handle: handle}, nil
}

// Close releases the claim. The kernel also releases it when the process exits.
func (i *Instance) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.handle == 0 {
		return nil
	}
	err := windows.CloseHandle(i.handle)
	if err == nil {
		i.handle = 0
	}
	return err
}
