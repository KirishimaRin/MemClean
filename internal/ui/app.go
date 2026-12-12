package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
)

const defaultTrayDestroyDelay = 30 * time.Second

// AppOptions controls frontend runtime behavior when launched from cmd/memclean.
type AppOptions struct {
	// Version is displayed in the About dialog and registered on mygo.App.
	Version string
	// ExternalScheduler disables the UI's built-in threshold/interval auto-clean
	// evaluator when the backend scheduler owns auto-cleaning.
	ExternalScheduler bool
	// DisableSingleInstance skips mygo.App.RequestSingleInstanceLock (e.g. in dev).
	DisableSingleInstance bool
	// TrayDestroyOverride forces TrayDestroyDelay / DisableTrayDestroy to take
	// precedence over Settings.General.TrayFreeGPUOnHide (e.g. via CLI flag).
	TrayDestroyOverride bool
	// TrayDestroyDelay controls how long a hidden main window stays alive in tray
	// mode before being destroyed to release D3D11 GPU memory. Defaults to 30s
	// when enabled.
	TrayDestroyDelay time.Duration
	// DisableTrayDestroy keeps the hidden main window alive when TrayDestroyOverride is set.
	DisableTrayDestroy bool
	// StartupTaskMismatch indicates TryAutoElevateScheduled detected that the
	// registered portable Skip-UAC task no longer matches this EXE path/hash.
	StartupTaskMismatch bool
	// OnReady runs on the main thread after tray/window initialization finishes.
	OnReady func(app *App)
	// OnShutdown runs on the main thread during OnWillQuit before the event loop stops.
	OnShutdown func()
}

// App orchestrates the single-window MemClean desktop UI: main window with
// embedded settings page, system tray, global hotkey, polling ticker, and BackendService.
type App struct {
	svc   BackendService
	opts  AppOptions
	store *Store

	mainWin    *mygo.Window
	mainView   *MainView
	settingsVw *SettingsView
	tray       *TrayController

	quitting       atomic.Bool
	elevating      atomic.Bool
	winVisible     atomic.Bool
	destroyingIdle atomic.Bool
	startupLoading atomic.Bool
	startupGen     atomic.Uint64

	regHotkey      string
	lastWinIconKey string

	// Latest snapshot & tray deduplication state used when no window is visible.
	snapMu      sync.Mutex
	latestSnap  MemorySnapshot
	lastTrayPct int
	lastTrayTip string

	destroyMu    sync.Mutex
	destroyTimer *time.Timer

	pollMu      sync.Mutex
	pollStop    chan struct{}
	pollResetCh chan time.Duration

	// On-demand Top 5 process sampler (strictly inactive while collapsed or hidden).
	topProcMu     sync.Mutex
	topProcCancel context.CancelFunc
	topProcGen    uint64
}

// NewApp constructs a MemClean UI application wired to any BackendService.
// All startup reads here are strictly fast (in-memory config + pure Win32 stats
// and token check); slow Windows Task Scheduler queries happen asynchronously.
func NewApp(svc BackendService, opts AppOptions) *App {
	if svc == nil {
		svc = NewMockService(false)
	}
	if opts.Version == "" {
		opts.Version = "0.1.0-dev"
	}
	if opts.TrayDestroyOverride && !opts.DisableTrayDestroy && opts.TrayDestroyDelay <= 0 {
		opts.TrayDestroyDelay = defaultTrayDestroyDelay
	}

	ctx := context.Background()
	cfg, err := svc.LoadSettings(ctx)
	if err != nil {
		cfg = DefaultSettings()
	}

	store := NewStore(cfg)
	priv := svc.GetPrivilegeStatus(ctx)
	snap, _ := svc.GetMemorySnapshot(ctx)
	logs, _ := svc.GetLogs(ctx, 100)
	autoStatus := svc.AutoCleanStatus()
	recoveries := svc.RecoveryNotices()
	store.Update(func(s *StoreState) {
		s.Privilege = priv
		s.Snapshot = snap
		s.Logs = logs
		s.AutoStatus = autoStatus
		s.RecoveryNotices = recoveries
		if opts.StartupTaskMismatch && !priv.IsAdmin {
			s.StartupTaskMismatch = true
			s.StartupMismatchBanner = true
		}
	})

	a := &App{
		svc:         svc,
		opts:        opts,
		store:       store,
		latestSnap:  snap,
		lastTrayPct: -1,
		pollResetCh: make(chan time.Duration, 1),
	}

	a.settingsVw = NewSettingsView(store, SettingsViewActions{
		OnSave:           a.saveEmbeddedSettings,
		OnReset:          a.ResetSettings,
		OnBack:           a.returnToMonitorPage,
		OnRequestElevate: a.requestElevationAsync,
		OnRetryStartup:   func() { a.loadStartupAsync(true) },
		OnRebindStartup:  a.rebindStartupTask,
	})

	a.mainView = NewMainView(store, a.settingsVw, MainViewActions{
		OnRequestClean:    a.RequestClean,
		OnConfirmClean:    a.confirmInlineClean,
		OnToggleAlwaysTop: a.toggleAlwaysOnTop,
		OnOpenSettings:    a.onEnterSettingsPage,
		OnCloseSettings:   a.returnToMonitorPage,
		OnOpenLogs:        a.refreshLogsAsync,
		OnClearLogs:       a.clearLogsAsync,
		OnCopyLogs:        func(text string) { mygo.Clipboard.WriteText(text) },
		OnExportLogs:      a.exportLogsAsync,
		OnOpenDataDir:     a.openDataDir,
		OnDismissRecovery: a.dismissRecoveryBanner,
		OnToggleTopProcs:  a.setTopProcsExpanded,
		OnRequestElevate:  a.requestElevationAsync,
		OnRefresh:         a.RefreshNowAsync,
	})

	return a
}

// Store exposes the reactive state store for external adapters or tests.
func (a *App) Store() *Store { return a.store }

// MainView exposes the primary view (useful for ui.NewTester unit tests).
func (a *App) MainView() *MainView { return a.mainView }

// SettingsView exposes the embedded settings view (useful for ui.NewTester unit tests).
func (a *App) SettingsView() *SettingsView { return a.settingsVw }

// Run starts the MyGo native event loop and blocks until the application exits.
func (a *App) Run() error {
	st := a.store.State()
	mygo.App.SetName("MemClean")
	mygo.App.SetVersion(a.opts.Version)

	if st.Settings.General.SingleInstance && !a.opts.DisableSingleInstance {
		if !mygo.App.RequestSingleInstanceLock() {
			return nil
		}
		mygo.App.OnSecondInstance(func(_ []string, _ string) {
			a.ShowMainWindow()
		})
	}

	ApplyThemeSource(st.Settings.General.Theme)

	// Keep running in the system tray when the window is closed/destroyed.
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		a.quitting.Store(true)
	})
	mygo.App.OnQuitCanceled(func() {
		a.quitting.Store(false)
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		a.cancelDestroyTimer()
		a.stopTopProcSampler()
		a.stopPolling()
		mygo.GlobalShortcut.UnregisterAll()
		if a.tray != nil {
			a.tray.Destroy()
		}
		if a.opts.OnShutdown != nil {
			a.opts.OnShutdown()
		}
	})

	mygo.App.WhenReady(a.onReady)
	return mygo.App.Run()
}

func (a *App) onReady() {
	st := a.store.State()
	cfg := st.Settings

	tray, err := NewTrayController(a.store, a.menuCallbacks(), a.handleTrayAction)
	trayFailed := err != nil
	if err == nil {
		a.tray = tray
		a.snapMu.Lock()
		a.lastTrayPct = ClampPercent(st.Snapshot.Physical.Percent)
		a.lastTrayTip = FormatTrayTooltip(st.Snapshot, cfg.General.Language)
		a.snapMu.Unlock()
	} else {
		tr := StringsFor(cfg.General.Language)
		a.store.Update(func(s *StoreState) {
			s.LastError = fmt.Sprintf(tr.TrayInitFailed, err.Error())
		})
	}

	// StartMinimized / login launch stays pure tray-resident with zero D3D11 window,
	// EXCEPT when tray creation failed: always surface the main window so the app
	// is never stranded unreachable in the background.
	if !shouldStartHidden(cfg.General.StartMinimized, mygo.App.WasOpenedAtLogin(), trayFailed) {
		a.ensureMainWindow(pageMonitor)
	}

	a.syncGlobalHotkey(cfg.Hotkey)
	a.startPolling(time.Duration(cfg.Tray.RefreshIntervalMs) * time.Millisecond)

	if a.opts.OnReady != nil {
		a.opts.OnReady(a)
	}
}

func shouldStartHidden(startMinimized, openedAtLogin, trayFailed bool) bool {
	return !trayFailed && (startMinimized || openedAtLogin)
}

func (a *App) menuCallbacks() MenuCallbacks {
	return MenuCallbacks{
		OnShowHide:        a.ToggleMainWindow,
		OnCleanNow:        a.RequestClean,
		OnToggleRegion:    a.toggleRegion,
		OnToggleAutoClean: a.toggleAutoClean,
		OnPauseAutoClean:  a.pauseAutoClean,
		OnResumeAutoClean: a.resumeAutoClean,
		OnToggleAlwaysTop: a.toggleAlwaysOnTop,
		OnToggleStartup:   a.toggleStartup,
		OnToggleSkipUAC:   a.toggleSkipUAC,
		OnRefresh:         a.RefreshNowAsync,
		OnSetTheme:        a.setTheme,
		OnSetLanguage:     a.setLanguage,
		OnOpenSettings:    a.OpenSettings,
		OnOpenLogs:        a.openLogsInMain,
		OnOpenPrivilege:   a.openPrivilegeInMain,
		OnOpenAbout:       a.openAboutInMain,
		OnQuit:            mygo.App.Quit,
	}
}

// ensureMainWindow restores the hidden main window or creates it on demand
// (reusing StateKey:"main" so position and size persist across destroy/recreate).
func (a *App) ensureMainWindow(target uiPage) {
	a.cancelDestroyTimer()

	// Pull the freshest background-sampled snapshot into Store before showing.
	a.snapMu.Lock()
	fresh := a.latestSnap
	a.snapMu.Unlock()
	if fresh.Physical.Total > 0 {
		a.store.Update(func(s *StoreState) {
			s.Snapshot = fresh
		})
	}

	if target == pageSettings {
		a.mainView.ShowSettingsPage()
		a.onEnterSettingsPage()
	} else {
		a.mainView.ShowMonitorPage()
	}

	cfg := a.store.State().Settings
	if a.mainWin == nil {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "MemClean",
			Width:           430,
			Height:          435,
			MinWidth:        380,
			MinHeight:       360,
			StateKey:        "main",
			AlwaysOnTop:     cfg.General.AlwaysOnTop,
			DisableMaximize: true,
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  36,
			Content:         mui.View(a.mainView.View),
		})
		win.OnClose(func(e *mygo.CloseEvent) {
			if !a.quitting.Load() && a.store.State().Settings.General.CloseToTray && a.tray != nil {
				e.PreventDefault()
				a.hideMainWindowToTray()
			}
		})
		win.OnClosed(func() {
			wasIdleDestroy := a.destroyingIdle.Swap(false)
			a.mainWin = nil
			a.winVisible.Store(false)
			a.lastWinIconKey = ""
			a.stopTopProcSampler()
			a.settingsVw.ReleasePreviewBitmaps()
			if wasIdleDestroy {
				go debug.FreeOSMemory()
				return
			}
			if !a.quitting.Load() && (!a.store.State().Settings.General.CloseToTray || a.tray == nil) {
				mygo.App.Quit()
			}
		})
		a.mainWin = win
		a.winVisible.Store(true)
		a.syncWindowIcon()
		a.RefreshNowAsync()
		return
	}

	if a.mainWin.IsMinimized() {
		a.mainWin.Restore()
	}
	a.mainWin.Show()
	a.mainWin.Focus()
	a.winVisible.Store(true)
	a.syncWindowIcon()
	a.mainWin.Invalidate()
	a.RefreshNowAsync()
	if target == pageMonitor && a.mainView.TopProcsOpen {
		a.setTopProcsExpanded(true)
	}
}

func (a *App) hideMainWindowToTray() {
	if a.mainWin == nil {
		return
	}
	a.winVisible.Store(false)
	a.mainWin.Hide()
	a.stopTopProcSampler()
	a.settingsVw.ReleasePreviewBitmaps()
	a.scheduleIdleDestroy()
}

func (a *App) effectiveTrayDestroyDelay() time.Duration {
	if a.opts.TrayDestroyOverride {
		if a.opts.DisableTrayDestroy || a.opts.TrayDestroyDelay <= 0 {
			return 0
		}
		return a.opts.TrayDestroyDelay
	}
	if !a.store.State().Settings.General.TrayFreeGPUOnHide {
		return 0
	}
	if a.opts.TrayDestroyDelay > 0 {
		return a.opts.TrayDestroyDelay
	}
	return defaultTrayDestroyDelay
}

func (a *App) scheduleIdleDestroy() {
	delay := a.effectiveTrayDestroyDelay()
	if delay <= 0 {
		a.cancelDestroyTimer()
		return
	}
	a.destroyMu.Lock()
	if a.destroyTimer != nil {
		a.destroyTimer.Stop()
	}
	a.destroyTimer = time.AfterFunc(delay, func() {
		mygo.RunOnMain(a.destroyIdleWindowOnMain)
	})
	a.destroyMu.Unlock()
}

func (a *App) cancelDestroyTimer() {
	a.destroyMu.Lock()
	if a.destroyTimer != nil {
		a.destroyTimer.Stop()
		a.destroyTimer = nil
	}
	a.destroyMu.Unlock()
}

func (a *App) destroyIdleWindowOnMain() {
	if a.mainWin == nil || a.winVisible.Load() || a.quitting.Load() {
		return
	}
	a.destroyingIdle.Store(true)
	a.mainWin.Destroy()
}

// ShowMainWindow restores (or recreates) and focuses the main window on Monitor page.
func (a *App) ShowMainWindow() {
	a.ensureMainWindow(pageMonitor)
}

// ToggleMainWindow hides the main window to tray if visible, or restores/recreates it.
func (a *App) ToggleMainWindow() {
	if a.mainWin != nil && a.winVisible.Load() && a.mainWin.IsVisible() && !a.mainWin.IsMinimized() {
		a.hideMainWindowToTray()
		return
	}
	a.ensureMainWindow(pageMonitor)
}

// OpenSettings brings up the single main window switched to the embedded Settings page.
func (a *App) OpenSettings() {
	a.ensureMainWindow(pageSettings)
}

func (a *App) onEnterSettingsPage() {
	a.stopTopProcSampler()
	st := a.store.State()
	switch st.StartupLoadState {
	case StartupLoadIdle:
		a.loadStartupAsync(false)
	case StartupLoadError:
		a.loadStartupAsync(true)
	}
	a.invalidateWindowIfVisible()
}

func (a *App) returnToMonitorPage() {
	a.mainView.ShowMonitorPage()
	if a.mainView.TopProcsOpen && a.winVisible.Load() {
		a.setTopProcsExpanded(true)
	}
	a.invalidateWindowIfVisible()
}

func (a *App) openLogsInMain() {
	a.ensureMainWindow(pageMonitor)
	a.mainView.LogsOpen = true
	a.refreshLogsAsync()
	a.invalidateWindowIfVisible()
}

func (a *App) openAboutInMain() {
	a.ensureMainWindow(pageMonitor)
	a.mainView.AboutOpen = true
	a.invalidateWindowIfVisible()
}

func (a *App) openPrivilegeInMain() {
	a.ensureMainWindow(pageMonitor)
	a.mainView.ElevateOpen = true
	a.invalidateWindowIfVisible()
}

func (a *App) handleTrayAction(act TrayAction) {
	switch act {
	case TrayActionToggleMain:
		a.ToggleMainWindow()
	case TrayActionCleanNow:
		a.RequestClean(CleanSourceTray)
	case TrayActionSettings:
		a.OpenSettings()
	case TrayActionLogs:
		a.openLogsInMain()
	}
}

// RequestClean starts a memory cleanup flow, honoring the confirmation dialog
// preference for user-initiated requests.
func (a *App) RequestClean(src CleanSource) {
	st := a.store.State()
	if st.Cleaning {
		return
	}
	isAuto := src == CleanSourceThreshold || src == CleanSourceInterval
	if !isAuto && st.Settings.ConfirmClean {
		// Use inline modal when the main window is visible; otherwise use native OS dialog.
		if a.mainWin != nil && a.winVisible.Load() && a.mainWin.IsVisible() && !a.mainWin.IsMinimized() {
			a.mainView.ConfirmSource = src
			a.mainView.ConfirmDontAsk = false
			a.mainView.ConfirmOpen = true
			a.mainWin.Invalidate()
			return
		}
		go func() {
			confirmed, dontAsk := ConfirmCleanNative(a.mainWin, st)
			if !confirmed {
				return
			}
			mygo.RunOnMain(func() {
				if dontAsk {
					a.disableConfirmBeforeClean()
				}
				a.executeCleanAsync(src)
			})
		}()
		return
	}
	a.executeCleanAsync(src)
}

func (a *App) confirmInlineClean(dontAskAgain bool) {
	src := a.mainView.ConfirmSource
	if src == "" {
		src = CleanSourceManual
	}
	if dontAskAgain {
		a.disableConfirmBeforeClean()
	}
	a.executeCleanAsync(src)
}

func (a *App) disableConfirmBeforeClean() {
	cfg := a.store.State().Settings
	if !cfg.ConfirmClean {
		return
	}
	cfg.ConfirmClean = false
	_ = a.applySettings(cfg, false)
}

func (a *App) executeCleanAsync(src CleanSource) {
	st := a.store.State()
	if st.Cleaning {
		return
	}
	a.store.Update(func(s *StoreState) {
		s.Cleaning = true
		s.LastError = ""
	})
	a.invalidateWindowIfVisible()

	regions := st.Settings.Regions
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		res, err := a.svc.CleanMemory(ctx, CleanRequest{
			Regions: regions,
			Source:  src,
		})
		logs, _ := a.svc.GetLogs(ctx, 100)

		mygo.RunOnMain(func() {
			if err == nil && res.After.Physical.Total > 0 {
				a.snapMu.Lock()
				a.latestSnap = res.After
				a.snapMu.Unlock()
			}
			next := a.store.Update(func(s *StoreState) {
				s.Cleaning = false
				if err != nil {
					s.LastError = FormatUserError(err.Error(), s.Settings.General.Language)
					return
				}
				if res.After.Physical.Total > 0 {
					s.Snapshot = res.After
				}
				s.LastClean = &res
				s.LastCleanKey = res.Timestamp.UnixNano()
				s.Logs = logs
				s.LastError = FormatCleanNotice(res, s.Settings.General.Language)
			})

			a.syncVisuals(next)

			if err == nil && next.Settings.Notifications && ShouldNotifyClean(res) && !next.AutoStatus.FullscreenSuppressed {
				var iconPNG []byte
				if a.tray != nil {
					iconPNG = a.tray.LastIconPNG()
				}
				ShowCleanNotification(res, next.Settings.General.Language, iconPNG, a.ShowMainWindow)
			}
		})
	}()
}

// ApplySettings validates, persists, and hot-applies updated settings across
// window, theme, tray, hotkey, startup registration, and polling interval.
func (a *App) ApplySettings(cfg Settings) error {
	prev := a.store.State().Settings
	startupChanged := prev.General.LoadOnStartup != cfg.General.LoadOnStartup ||
		prev.General.SkipUAC != cfg.General.SkipUAC
	return a.applySettings(cfg, startupChanged)
}

func (a *App) saveEmbeddedSettings(cfg Settings, startupChanged bool) error {
	return a.applySettings(cfg, startupChanged)
}

func (a *App) applySettings(cfg Settings, startupChanged bool) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	ctx := context.Background()
	if err := a.svc.SaveSettings(ctx, cfg); err != nil {
		return err
	}
	if startupChanged {
		if err := a.svc.SetStartupEnabled(ctx, cfg.General.LoadOnStartup, cfg.General.SkipUAC); err != nil {
			if errors.Is(err, ErrStartupHintWrite) {
				// Windows task was committed; refresh startup state asynchronously so
				// Settings stays consistent while prompting the user to re-save.
				a.loadStartupAsync(true)
			}
			return err
		}
		a.startupGen.Add(1)
	}

	// Read privilege outside store lock so Store.Update never performs I/O under lock.
	priv := a.svc.GetPrivilegeStatus(ctx)
	next := a.store.Update(func(s *StoreState) {
		s.Settings = cfg
		s.Privilege = priv
		if startupChanged {
			s.StartupLoadState = StartupLoadReady
			s.StartupLoadErr = ""
			s.StartupTaskMismatch = false
			s.StartupMismatchBanner = false
		}
	})

	if !a.opts.TrayDestroyOverride && !cfg.General.TrayFreeGPUOnHide {
		a.cancelDestroyTimer()
	}

	ApplyThemeSource(cfg.General.Theme)
	if a.mainWin != nil {
		a.mainWin.SetAlwaysOnTop(cfg.General.AlwaysOnTop)
	}
	a.syncGlobalHotkey(cfg.Hotkey)
	a.resetPollingInterval(time.Duration(cfg.Tray.RefreshIntervalMs) * time.Millisecond)
	a.syncVisuals(next)
	return nil
}

// ResetSettings restores defaults via BackendService and applies them live.
func (a *App) ResetSettings() (Settings, error) {
	cfg, err := a.svc.ResetSettings(context.Background())
	if err != nil {
		return Settings{}, err
	}
	if err := a.applySettings(cfg, false); err != nil {
		return Settings{}, err
	}
	return cfg, nil
}

func (a *App) rebindStartupTask(autoStart bool, skipUAC bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.svc.SetStartupEnabled(ctx, autoStart, skipUAC); err != nil {
		if errors.Is(err, ErrStartupHintWrite) {
			a.loadStartupAsync(true)
		}
		return err
	}
	a.startupGen.Add(1)
	priv := a.svc.GetPrivilegeStatus(ctx)
	a.store.Update(func(s *StoreState) {
		s.Settings.General.LoadOnStartup = autoStart
		s.Settings.General.SkipUAC = skipUAC
		s.Privilege = priv
		s.StartupLoadState = StartupLoadReady
		s.StartupLoadErr = ""
		s.StartupTaskMismatch = false
		s.StartupMismatchBanner = false
	})
	a.settingsVw.SyncStartupFromStore(StartupOptions{AutoStart: autoStart, SkipUAC: skipUAC})
	a.invalidateWindowIfVisible()
	return nil
}

func (a *App) loadStartupAsync(force bool) {
	st := a.store.State()
	if !force && st.StartupLoadState == StartupLoadReady {
		return
	}
	if !a.startupLoading.CompareAndSwap(false, true) {
		return
	}

	gen := a.startupGen.Load()
	a.store.Update(func(s *StoreState) {
		s.StartupLoadState = StartupLoadLoading
		s.StartupLoadErr = ""
		s.StartupTaskMismatch = false
	})
	a.invalidateWindowIfVisible()

	go func() {
		defer a.startupLoading.Store(false)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var (
			opts StartupOptions
			err  error
		)
		if force {
			opts, err = a.svc.RefreshStartupOptions(ctx)
		} else {
			opts, err = a.svc.GetStartupOptions(ctx)
		}
		cancel()

		mygo.RunOnMain(func() {
			if a.quitting.Load() || a.startupGen.Load() != gen {
				return
			}
			a.store.Update(func(s *StoreState) {
				if err != nil {
					s.StartupLoadState = StartupLoadError
					s.StartupLoadErr = err.Error()
					s.StartupTaskMismatch = errors.Is(err, ErrTaskMismatch)
					return
				}
				s.StartupLoadState = StartupLoadReady
				s.StartupLoadErr = ""
				s.StartupTaskMismatch = false
				s.Settings.General.LoadOnStartup = opts.AutoStart
				s.Settings.General.SkipUAC = opts.SkipUAC
				s.Privilege.StartupTaskActive = opts.SkipUAC
			})
			if err == nil {
				a.settingsVw.SyncStartupFromStore(opts)
			}
			a.invalidateWindowIfVisible()
		})
	}()
}

func (a *App) toggleRegion(mask RegionMask) {
	cfg := a.store.State().Settings
	nextMask := cfg.Regions.Toggle(mask)
	if nextMask == 0 {
		return
	}
	cfg.Regions = nextMask
	_ = a.applySettings(cfg, false)
}

func (a *App) toggleAutoClean(enabled bool) {
	cfg := a.store.State().Settings
	if enabled {
		if !cfg.Auto.ThresholdEnabled && !cfg.Auto.IntervalEnabled {
			cfg.Auto.ThresholdEnabled = true
		}
	} else {
		cfg.Auto.ThresholdEnabled = false
		cfg.Auto.IntervalEnabled = false
	}
	_ = a.applySettings(cfg, false)
}

func (a *App) toggleAlwaysOnTop(enabled bool) {
	cfg := a.store.State().Settings
	cfg.General.AlwaysOnTop = enabled
	_ = a.applySettings(cfg, false)
}

func (a *App) toggleStartup(enabled bool) {
	cfg := a.store.State().Settings
	cfg.General.LoadOnStartup = enabled
	if !enabled {
		cfg.General.SkipUAC = false
	}
	_ = a.applySettings(cfg, true)
}

func (a *App) toggleSkipUAC(enabled bool) {
	cfg := a.store.State().Settings
	cfg.General.SkipUAC = enabled
	if enabled {
		cfg.General.LoadOnStartup = true
	}
	_ = a.applySettings(cfg, true)
}

func (a *App) setTheme(mode ThemeMode) {
	cfg := a.store.State().Settings
	cfg.General.Theme = mode
	_ = a.applySettings(cfg, false)
}

func (a *App) setLanguage(lang Language) {
	cfg := a.store.State().Settings
	cfg.General.Language = lang
	_ = a.applySettings(cfg, false)
}

func (a *App) syncGlobalHotkey(hk HotkeyConfig) {
	if a.regHotkey != "" {
		mygo.GlobalShortcut.Unregister(a.regHotkey)
		a.regHotkey = ""
	}
	acc := FormatHotkeyAccelerator(hk)
	if acc == "" {
		a.store.Update(func(s *StoreState) {
			s.HotkeyStatus = ""
			s.HotkeyRegistered = false
			s.HotkeyError = ""
		})
		return
	}
	if err := mygo.GlobalShortcut.Register(acc, func() {
		a.RequestClean(CleanSourceHotkey)
	}); err != nil {
		a.store.Update(func(s *StoreState) {
			s.HotkeyStatus = fmt.Sprintf("hotkey %s failed: %v", acc, err)
			s.HotkeyRegistered = false
			s.HotkeyError = err.Error()
		})
		return
	}
	a.regHotkey = acc
	a.store.Update(func(s *StoreState) {
		s.HotkeyStatus = acc
		s.HotkeyRegistered = true
		s.HotkeyError = ""
	})
}

// RefreshNowAsync polls a fresh memory snapshot off the main thread.
// When no window is visible (tray-resident mode), avoids Store churn, window
// SetIcon calls, and UI Invalidate completely; only wakes the main thread when
// the integer physical percentage or tray tooltip text actually changes.
func (a *App) RefreshNowAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		snap, err := a.svc.GetMemorySnapshot(ctx)
		if err != nil {
			return
		}

		// Fast path when main window is hidden or destroyed in tray mode.
		if !a.winVisible.Load() {
			cfg := a.store.State().Settings
			pct := ClampPercent(snap.Physical.Percent)
			tip := FormatTrayTooltip(snap, cfg.General.Language)

			a.snapMu.Lock()
			a.latestSnap = snap
			changed := pct != a.lastTrayPct || tip != a.lastTrayTip
			if changed {
				a.lastTrayPct = pct
				a.lastTrayTip = tip
			}
			a.snapMu.Unlock()

			if changed && a.tray != nil {
				mygo.RunOnMain(func() {
					if !a.quitting.Load() && a.tray != nil {
						a.tray.RefreshSnapshot(snap, cfg)
					}
				})
			}

			if !a.opts.ExternalScheduler {
				a.store.Update(func(s *StoreState) { s.Snapshot = snap })
				if src, fire := a.store.EvaluateAutoClean(time.Now()); fire {
					mygo.RunOnMain(func() { a.RequestClean(src) })
				}
			}
			return
		}

		// Window-visible path: update Store and redraw main window + tray.
		a.snapMu.Lock()
		a.latestSnap = snap
		a.snapMu.Unlock()

		mygo.RunOnMain(func() {
			if a.quitting.Load() {
				return
			}
			next := a.store.Update(func(s *StoreState) {
				s.Snapshot = snap
			})
			a.syncVisuals(next)

			if !a.opts.ExternalScheduler {
				if src, fire := a.store.EvaluateAutoClean(time.Now()); fire {
					a.RequestClean(src)
				}
			}
		})
	}()
}

func (a *App) refreshLogsAsync() {
	go func() {
		logs, err := a.svc.GetLogs(context.Background(), 100)
		if err != nil {
			return
		}
		mygo.RunOnMain(func() {
			a.store.Update(func(s *StoreState) { s.Logs = logs })
			a.invalidateWindowIfVisible()
		})
	}()
}

func (a *App) clearLogsAsync() {
	lang := a.store.State().Settings.General.Language
	parent := a.mainWin
	go func() {
		if !ConfirmClearLogsNative(parent, lang) {
			return
		}
		err := a.svc.ClearLogs(context.Background())
		logs, _ := a.svc.GetLogs(context.Background(), 100)
		mygo.RunOnMain(func() {
			if a.quitting.Load() {
				return
			}
			a.store.Update(func(s *StoreState) {
				s.Logs = logs
				if err != nil {
					s.LastError = FormatUserError(err.Error(), s.Settings.General.Language)
				}
			})
			a.invalidateWindowIfVisible()
		})
	}()
}

func (a *App) exportLogsAsync() {
	st := a.store.State()
	text := FormatLogsPlainText(st.Logs, st.Settings.General.Language)
	lang := st.Settings.General.Language
	tr := StringsFor(lang)
	parent := a.mainWin
	defaultName := fmt.Sprintf("memclean-log-%s.txt", time.Now().Format("20060102-150405"))
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      parent,
			Title:       tr.BtnExportLogs,
			DefaultPath: defaultName,
			Filters: []mygo.FileFilter{
				{Name: "Text Log (*.txt)", Extensions: []string{"txt", "log"}},
			},
		})
		if err != nil || path == "" {
			return
		}
		if writeErr := os.WriteFile(path, []byte(text), 0o600); writeErr != nil {
			mygo.RunOnMain(func() {
				a.store.Update(func(s *StoreState) {
					s.LastError = writeErr.Error()
				})
				a.invalidateWindowIfVisible()
			})
			return
		}
		mygo.RunOnMain(func() {
			a.mainView.ShowToast(tr.ExportedToast + ": " + filepath.Base(path))
			a.invalidateWindowIfVisible()
		})
	}()
}

func (a *App) openDataDir() {
	dir := a.svc.DataDir()
	if dir == "" {
		return
	}
	go func() {
		_ = mygo.Shell.OpenPath(dir)
	}()
}

func (a *App) dismissRecoveryBanner() {
	a.store.Update(func(s *StoreState) {
		s.RecoveryDismissed = true
	})
	a.invalidateWindowIfVisible()
}

func (a *App) pauseAutoClean(minutes int) {
	go func() {
		_ = a.svc.PauseAutoClean(minutes)
		status := a.svc.AutoCleanStatus()
		mygo.RunOnMain(func() {
			if a.quitting.Load() {
				return
			}
			next := a.store.Update(func(s *StoreState) {
				s.AutoStatus = status
			})
			a.syncVisuals(next)
		})
	}()
}

func (a *App) resumeAutoClean() {
	go func() {
		_ = a.svc.ResumeAutoClean()
		status := a.svc.AutoCleanStatus()
		mygo.RunOnMain(func() {
			if a.quitting.Load() {
				return
			}
			next := a.store.Update(func(s *StoreState) {
				s.AutoStatus = status
			})
			a.syncVisuals(next)
		})
	}()
}

func (a *App) setTopProcsExpanded(open bool) {
	if !open {
		a.stopTopProcSampler()
		return
	}
	if a.quitting.Load() {
		return
	}
	a.topProcMu.Lock()
	if a.topProcCancel != nil {
		a.topProcCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.topProcGen++
	gen := a.topProcGen
	a.topProcCancel = cancel
	a.topProcMu.Unlock()

	a.store.Update(func(s *StoreState) {
		s.TopProcessesLoading = true
		s.TopProcessesError = ""
	})
	a.invalidateWindowIfVisible()

	go func() {
		sampleOnce := func() {
			reqCtx, reqCancel := context.WithTimeout(ctx, 3*time.Second)
			procs, err := a.svc.TopProcesses(reqCtx, 5)
			reqCancel()
			if ctx.Err() != nil {
				return
			}
			mygo.RunOnMain(func() {
				a.topProcMu.Lock()
				stale := a.topProcGen != gen
				a.topProcMu.Unlock()
				if stale || a.quitting.Load() || !a.mainView.TopProcsOpen {
					return
				}
				a.store.Update(func(s *StoreState) {
					s.TopProcessesLoading = false
					if err != nil {
						s.TopProcessesError = err.Error()
						return
					}
					s.TopProcesses = procs
					s.TopProcessesError = ""
				})
				a.invalidateWindowIfVisible()
			})
		}

		sampleOnce()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !a.winVisible.Load() {
					return
				}
				sampleOnce()
			}
		}
	}()
}

func (a *App) stopTopProcSampler() {
	a.topProcMu.Lock()
	a.topProcGen++
	cancel := a.topProcCancel
	a.topProcCancel = nil
	a.topProcMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *App) requestElevationAsync() {
	if !a.elevating.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer a.elevating.Store(false)

		ctx := context.Background()
		err := a.svc.RequestElevation(ctx)
		if errors.Is(err, ErrElevationCanceled) {
			return
		}
		if err != nil && !errors.Is(err, ErrAlreadyElevated) {
			mygo.RunOnMain(func() {
				if a.quitting.Load() {
					return
				}
				next := a.store.Update(func(s *StoreState) {
					tr := StringsFor(s.Settings.General.Language)
					s.LastError = fmt.Sprintf(tr.ElevateFailed, FormatUserError(err.Error(), s.Settings.General.Language))
				})
				a.syncVisuals(next)
			})
			return
		}

		if a.quitting.Load() {
			return
		}
		priv := a.svc.GetPrivilegeStatus(ctx)
		mygo.RunOnMain(func() {
			if a.quitting.Load() {
				return
			}
			next := a.store.Update(func(s *StoreState) {
				s.Privilege = priv
				s.LastError = ""
			})
			a.mainView.ShowToast(StringsFor(next.Settings.General.Language).ElevateSuccess)
			a.syncVisuals(next)
		})
	}()
}

func (a *App) startPolling(interval time.Duration) {
	a.pollMu.Lock()
	if a.pollStop != nil {
		close(a.pollStop)
	}
	stop := make(chan struct{})
	a.pollStop = stop
	a.pollMu.Unlock()

	if interval < 250*time.Millisecond {
		interval = time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case nextDur := <-a.pollResetCh:
				if nextDur < 250*time.Millisecond {
					nextDur = time.Second
				}
				ticker.Reset(nextDur)
			case <-ticker.C:
				a.RefreshNowAsync()
			}
		}
	}()
}

func (a *App) resetPollingInterval(interval time.Duration) {
	select {
	case a.pollResetCh <- interval:
	default:
	}
}

func (a *App) stopPolling() {
	a.pollMu.Lock()
	if a.pollStop != nil {
		close(a.pollStop)
		a.pollStop = nil
	}
	a.pollMu.Unlock()
}

func (a *App) syncWindowIcon() {
	if a.mainWin == nil || a.tray == nil || !a.winVisible.Load() {
		return
	}
	key := a.tray.LastIconKey()
	if key == "" || key == a.lastWinIconKey {
		return
	}
	if png := a.tray.LastIconPNG(); len(png) > 0 {
		if err := a.mainWin.SetIcon(png); err == nil {
			a.lastWinIconKey = key
		}
	}
}

func (a *App) syncVisuals(st StoreState) {
	if a.tray != nil {
		a.tray.Refresh(st)
		a.snapMu.Lock()
		a.lastTrayPct = ClampPercent(st.Snapshot.Physical.Percent)
		a.lastTrayTip = FormatTrayTooltip(st.Snapshot, st.Settings.General.Language)
		a.snapMu.Unlock()
	}
	if a.winVisible.Load() && a.mainWin != nil {
		a.syncWindowIcon()
		a.mainWin.Invalidate()
	}
}

func (a *App) invalidateWindowIfVisible() {
	if a.winVisible.Load() && a.mainWin != nil {
		a.mainWin.Invalidate()
	}
}

// HandleBackendClean merges a backend-emitted cleanup event (such as automatic
// threshold/interval runs from internal/backend/scheduler) into the UI store,
// refreshes tray/window, and raises a notification if it wasn't already
// handled by the local CleanMemory return path. Safe to call from any goroutine.
func (a *App) HandleBackendClean(res CleanResult, logs []CleanLogEntry) {
	if res.After.Physical.Total > 0 {
		a.snapMu.Lock()
		a.latestSnap = res.After
		a.snapMu.Unlock()
	}
	mygo.RunOnMain(func() {
		duplicate := false
		next := a.store.Update(func(s *StoreState) {
			key := res.Timestamp.UnixNano()
			if (key != 0 && s.LastCleanKey == key) ||
				(s.LastClean != nil &&
					s.LastClean.Timestamp.Equal(res.Timestamp) &&
					s.LastClean.Regions == res.Regions &&
					s.LastClean.ReleasedBytes == res.ReleasedBytes) {
				duplicate = true
			}
			if res.After.Physical.Total > 0 {
				s.Snapshot = res.After
			}
			s.LastClean = &res
			s.LastCleanKey = key
			if logs != nil {
				s.Logs = logs
			}
			notice := FormatCleanNotice(res, s.Settings.General.Language)
			if notice != "" {
				s.LastError = notice
			} else if !duplicate {
				s.LastError = ""
			}
		})

		a.syncVisuals(next)

		if !duplicate && next.Settings.Notifications && ShouldNotifyClean(res) && !next.AutoStatus.FullscreenSuppressed {
			var iconPNG []byte
			if a.tray != nil {
				iconPNG = a.tray.LastIconPNG()
			}
			ShowCleanNotification(res, next.Settings.General.Language, iconPNG, a.ShowMainWindow)
		}
	})
}

// HandleBackendAutoStatus updates live pause/fullscreen/permission-paused auto-clean
// state from backend auto_status events. Safe to call from any goroutine.
func (a *App) HandleBackendAutoStatus(status AutoCleanStatus, reason string, requiresElevation bool) {
	mygo.RunOnMain(func() {
		if a.quitting.Load() {
			return
		}
		next := a.store.Update(func(s *StoreState) {
			wasPermPaused := s.AutoStatus.PermissionPaused
			s.AutoStatus = status
			if reason == "permission_denied" && status.PermissionPaused && !wasPermPaused {
				tr := StringsFor(s.Settings.General.Language)
				if requiresElevation {
					s.LastError = tr.AutoPermPausedAdmin
				} else {
					s.LastError = tr.AutoPermPausedToken
				}
			}
		})
		a.syncVisuals(next)
	})
}

// HandleBackendHistoryCleared refreshes the log list after backend history_cleared events.
func (a *App) HandleBackendHistoryCleared(logs []CleanLogEntry) {
	mygo.RunOnMain(func() {
		if a.quitting.Load() {
			return
		}
		a.store.Update(func(s *StoreState) {
			s.Logs = logs
		})
		a.invalidateWindowIfVisible()
	})
}

// HandleBackendConfig refreshes UI theme, always-on-top, global hotkey,
// polling cadence, and tray visuals after an external config event.
// Safe to call from any goroutine.
func (a *App) HandleBackendConfig(cfg Settings) {
	mygo.RunOnMain(func() {
		next := a.store.Update(func(s *StoreState) {
			// Preserve asynchronously queried startup flags when external config arrives.
			cfg.General.LoadOnStartup = s.Settings.General.LoadOnStartup
			cfg.General.SkipUAC = s.Settings.General.SkipUAC
			s.Settings = cfg
		})
		ApplyThemeSource(cfg.General.Theme)
		if a.mainWin != nil {
			a.mainWin.SetAlwaysOnTop(cfg.General.AlwaysOnTop)
		}
		a.syncGlobalHotkey(cfg.Hotkey)
		a.resetPollingInterval(time.Duration(cfg.Tray.RefreshIntervalMs) * time.Millisecond)
		a.syncVisuals(next)
	})
}

// HandleBackendError surfaces an asynchronous scheduler/backend error message
// in the main window. Safe to call from any goroutine.
func (a *App) HandleBackendError(msg string) {
	mygo.RunOnMain(func() {
		a.store.Update(func(s *StoreState) {
			s.LastError = FormatUserError(msg, s.Settings.General.Language)
		})
		a.invalidateWindowIfVisible()
	})
}

// HandleBackendResync reloads config, logs, auto-clean status, and memory snapshot
// after an event sequence gap. Safe to call from any goroutine.
func (a *App) HandleBackendResync(cfg Settings, snap MemorySnapshot, logs []CleanLogEntry, autoStatus AutoCleanStatus) {
	if snap.Physical.Total > 0 {
		a.snapMu.Lock()
		a.latestSnap = snap
		a.snapMu.Unlock()
	}
	mygo.RunOnMain(func() {
		next := a.store.Update(func(s *StoreState) {
			cfg.General.LoadOnStartup = s.Settings.General.LoadOnStartup
			cfg.General.SkipUAC = s.Settings.General.SkipUAC
			s.Settings = cfg
			s.AutoStatus = autoStatus
			if snap.Physical.Total > 0 {
				s.Snapshot = snap
			}
			s.Logs = logs
		})
		ApplyThemeSource(cfg.General.Theme)
		if a.mainWin != nil {
			a.mainWin.SetAlwaysOnTop(cfg.General.AlwaysOnTop)
		}
		a.syncGlobalHotkey(cfg.Hotkey)
		a.resetPollingInterval(time.Duration(cfg.Tray.RefreshIntervalMs) * time.Millisecond)
		a.syncVisuals(next)
	})
}

// Quit requests a graceful application exit from any goroutine (e.g. after UAC
// elevation relaunch succeeds). MyGo's own stopGrace handles event-loop teardown
// without abruptly interrupting handle cleanup or single-instance handoff.
func (a *App) Quit() {
	a.quitting.Store(true)
	mygo.App.Quit()
}
