package system

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var queryNotificationState = windows.NewLazySystemDLL("shell32.dll").NewProc("SHQueryUserNotificationState")

// SuppressAutoClean is called only when a rule would otherwise start a batch.
// A full-screen desktop application may report BUSY instead of the D3D state.
func SuppressAutoClean() (bool, error) {
	if err := queryNotificationState.Find(); err != nil {
		return false, err
	}
	var state uint32
	hr, _, _ := queryNotificationState.Call(uintptr(unsafe.Pointer(&state)))
	if uint32(hr) != 0 {
		return false, fmt.Errorf("SHQueryUserNotificationState: HRESULT 0x%08X", uint32(hr))
	}
	return suppressForState(state), nil
}

func suppressForState(state uint32) bool {
	const (
		busy                 = 2
		runningD3DFullScreen = 3
		presentationMode     = 4
	)
	return state == busy || state == runningD3DFullScreen || state == presentationMode
}
