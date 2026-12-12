package ui

import (
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const doubleClickWindow = 280 * time.Millisecond

// TrayController manages the Windows notification-area icon, dynamic percentage
// rasterization, left/double/middle/right click routing, and right-click popup menu.
type TrayController struct {
	tray        *mygo.Tray
	store       *Store
	callbacks   MenuCallbacks
	onAction    func(TrayAction)
	lastIconKey string
	lastPNG     []byte
	lastTip     string

	clickMu    sync.Mutex
	clickTimer *time.Timer
}

// NewTrayController creates and attaches the Windows system tray icon.
// Must be called after mygo.App is ready (inside App.WhenReady).
func NewTrayController(store *Store, cb MenuCallbacks, onAction func(TrayAction)) (*TrayController, error) {
	st := store.State()
	initInput := TrayRenderInput{
		Percent:        ClampPercent(st.Snapshot.Physical.Percent),
		WarningPercent: st.Settings.WarningPercent,
		DangerPercent:  st.Settings.DangerPercent,
		TaskbarDark:    true,
		Style:          st.Settings.Tray,
		Size:           32,
	}
	pngBytes, err := RenderTrayIconPNG(initInput)
	if err != nil {
		return nil, err
	}

	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "memclean-main-tray",
		Icon:    pngBytes,
		ToolTip: FormatTrayTooltip(st.Snapshot, st.Settings.General.Language),
	})
	if err != nil {
		return nil, err
	}

	tc := &TrayController{
		tray:        tray,
		store:       store,
		callbacks:   cb,
		onAction:    onAction,
		lastIconKey: trayCacheKey(initInput),
		lastPNG:     pngBytes,
	}

	// Re-render right away with the real Windows taskbar dark/light state.
	tc.Refresh(store.State())

	tray.OnAppearanceChange(func() {
		tc.Refresh(tc.store.State())
	})
	tray.OnClick(tc.handlePrimaryClick)
	tray.OnRightClick(tc.handleRightClick)

	return tc, nil
}

// Refresh updates the tray icon PNG (only when pixels would change) and tooltip.
func (tc *TrayController) Refresh(st StoreState) {
	tc.RefreshSnapshot(st.Snapshot, st.Settings)
}

// RefreshSnapshot updates the tray icon and tooltip directly from a snapshot
// and settings without requiring a full StoreState clone.
func (tc *TrayController) RefreshSnapshot(snap MemorySnapshot, cfg Settings) {
	if tc == nil || tc.tray == nil {
		return
	}
	in := TrayRenderInput{
		Percent:        ClampPercent(snap.Physical.Percent),
		WarningPercent: cfg.WarningPercent,
		DangerPercent:  cfg.DangerPercent,
		TaskbarDark:    tc.tray.Dark(),
		Style:          cfg.Tray,
		Size:           32,
	}
	key := trayCacheKey(in)
	if key != tc.lastIconKey {
		if pngBytes, err := RenderTrayIconPNG(in); err == nil {
			if err := tc.tray.SetIcon(pngBytes, false); err == nil {
				tc.lastIconKey = key
				tc.lastPNG = pngBytes
			}
		}
	}

	tip := FormatTrayTooltip(snap, cfg.General.Language)
	if tip != tc.lastTip {
		tc.tray.SetToolTip(tip)
		tc.lastTip = tip
	}
}

// LastIconKey returns the cache key of the currently rendered tray icon.
func (tc *TrayController) LastIconKey() string {
	if tc == nil {
		return ""
	}
	return tc.lastIconKey
}

// LastIconPNG returns the most recently rendered tray icon PNG bytes (useful for notifications).
func (tc *TrayController) LastIconPNG() []byte {
	if tc == nil {
		return nil
	}
	return tc.lastPNG
}

// HandleMiddleClick dispatches the configured middle-click tray action.
// Note: github.com/egoist/mygo@v0.10.0 Windows tray backend currently forwards
// WM_LBUTTONUP and WM_RBUTTONUP; this hook is exposed so a Phase 2 extension
// or upstream WM_MBUTTONUP hook can wire middle-click directly.
func (tc *TrayController) HandleMiddleClick() {
	if tc == nil || tc.onAction == nil {
		return
	}
	act := tc.store.State().Settings.Tray.MiddleClickAction
	if act != TrayActionNone {
		tc.onAction(act)
	}
}

func (tc *TrayController) handlePrimaryClick() {
	if tc == nil || tc.onAction == nil {
		return
	}
	trayCfg := tc.store.State().Settings.Tray
	leftAct := trayCfg.LeftClickAction
	dblAct := trayCfg.DoubleClickAction

	// If no double-click action is configured, trigger single-click with zero latency.
	if dblAct == TrayActionNone {
		if leftAct != TrayActionNone {
			tc.onAction(leftAct)
		}
		return
	}

	tc.clickMu.Lock()
	if tc.clickTimer != nil {
		tc.clickTimer.Stop()
		tc.clickTimer = nil
		tc.clickMu.Unlock()
		tc.onAction(dblAct)
		return
	}
	tc.clickTimer = time.AfterFunc(doubleClickWindow, func() {
		tc.clickMu.Lock()
		tc.clickTimer = nil
		tc.clickMu.Unlock()
		if leftAct != TrayActionNone {
			mygo.RunOnMain(func() {
				tc.onAction(leftAct)
			})
		}
	})
	tc.clickMu.Unlock()
}

func (tc *TrayController) handleRightClick() {
	if tc == nil || tc.tray == nil {
		return
	}
	st := tc.store.State()
	menu := BuildTrayMenu(st.Settings, st.AutoStatus, tc.callbacks)
	tc.tray.SetMenu(menu)
	defer tc.tray.SetMenu(nil)
	tc.tray.PopUpMenu()
}

// Destroy cancels pending click timers and removes the notification-area icon.
func (tc *TrayController) Destroy() {
	if tc == nil {
		return
	}
	tc.clickMu.Lock()
	if tc.clickTimer != nil {
		tc.clickTimer.Stop()
		tc.clickTimer = nil
	}
	tc.clickMu.Unlock()
	if tc.tray != nil {
		tc.tray.Destroy()
	}
}
