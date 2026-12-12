//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
	"memclean/internal/backend/memory"
	"memclean/internal/backend/service"
	"memclean/internal/backend/store"
	"memclean/internal/backend/system"
	"memclean/internal/ui"
)

const sidecarFileName = "ui-settings.json"

// uiSidecar stores lightweight frontend-only preferences alongside config.json
// without altering internal/backend/store's strict schema.
type uiSidecar struct {
	TrayFreeGPUOnHide bool `json:"trayFreeGpuOnHide,omitempty"`
}

// backendAdapter adapts *service.BackendService to internal/ui.BackendService
// and bridges backend Subscribe events into the native MyGo UI.
type backendAdapter struct {
	dataDir string

	mu            sync.RWMutex
	svc           *service.BackendService
	instance      *system.Instance
	sidecar       uiSidecar
	startup       system.StartupOptions
	startupLoaded bool
	app           *ui.App
	unsub         func()
	bridgeDone    chan struct{}
	closed        bool

	// onElevatedRelaunch is called after service.RequestElevation succeeds and
	// the old backend/instance lock have been shut down.
	onElevatedRelaunch func()
	// requestElevation defaults to service.RequestElevation; overridable in tests.
	requestElevation func(ctx context.Context, s *service.BackendService) error
}

func resolveDataDir(dir string) (string, error) {
	if dir == "" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			var err error
			if base, err = os.UserConfigDir(); err != nil {
				return "", err
			}
		}
		dir = filepath.Join(base, "MemClean")
	}
	return filepath.Abs(dir)
}

func newBackendAdapter(dataDir string, svc *service.BackendService, inst *system.Instance) (*backendAdapter, error) {
	absDir, err := resolveDataDir(dataDir)
	if err != nil {
		return nil, err
	}
	a := &backendAdapter{
		dataDir:          absDir,
		svc:              svc,
		instance:         inst,
		requestElevation: service.RequestElevation,
	}
	a.loadSidecar()
	return a, nil
}

func (a *backendAdapter) sidecarPath() string {
	return filepath.Join(a.dataDir, sidecarFileName)
}

func (a *backendAdapter) loadSidecar() {
	raw, err := os.ReadFile(a.sidecarPath())
	if err != nil {
		return
	}
	var sc uiSidecar
	if json.Unmarshal(raw, &sc) == nil {
		a.sidecar = sc
	}
}

func (a *backendAdapter) saveSidecarLocked() error {
	if err := os.MkdirAll(a.dataDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(a.sidecar, "", "  ")
	if err != nil {
		return err
	}
	tmp := a.sidecarPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, a.sidecarPath()); err != nil {
		_ = os.Remove(tmp)
		return os.WriteFile(a.sidecarPath(), data, 0o600)
	}
	return nil
}

func (a *backendAdapter) currentService() (*service.BackendService, error) {
	a.mu.RLock()
	svc := a.svc
	a.mu.RUnlock()
	if svc == nil {
		return nil, service.ErrClosed
	}
	return svc, nil
}

// StartEventBridge subscribes to backend events and forwards clean, config, and
// error events to the UI App on its main thread.
func (a *backendAdapter) StartEventBridge(app *ui.App) {
	a.mu.Lock()
	a.app = app
	if a.onElevatedRelaunch == nil && app != nil {
		a.onElevatedRelaunch = app.Quit
	}
	a.startBridgeLocked()
	a.mu.Unlock()
}

func (a *backendAdapter) startBridgeLocked() {
	if a.svc == nil || a.app == nil || a.closed {
		return
	}
	if a.unsub != nil {
		a.unsub()
		a.unsub = nil
	}
	ch, unsub := service.Subscribe(a.svc)
	done := make(chan struct{})
	a.unsub = unsub
	a.bridgeDone = done
	app := a.app

	go func() {
		defer close(done)
		// Sync initial auto-clean status right after subscribing per contract.
		app.HandleBackendAutoStatus(a.AutoCleanStatus(), "", false)

		var lastSeq uint64
		var lastRequiresElevation bool
		for ev := range ch {
			if lastSeq > 0 && ev.Sequence > lastSeq+1 {
				// Sequence gap detected: resync config, snapshot, logs, and auto status per contract.
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				cfg, errCfg := a.LoadSettings(ctx)
				snap, _ := a.GetMemorySnapshot(ctx)
				logs, _ := a.GetLogs(ctx, 100)
				autoStatus := a.AutoCleanStatus()
				cancel()
				if errCfg == nil {
					app.HandleBackendResync(cfg, snap, logs, autoStatus)
				}
			}
			lastSeq = ev.Sequence

			switch ev.Kind {
			case "clean":
				if ev.Report != nil {
					lastRequiresElevation = ev.Report.RequiresElevation
					res := toUICleanResult(*ev.Report, sourceFromTrigger(ev.Report.Result.Trigger))
					logs, _ := a.GetLogs(context.Background(), 100)
					app.HandleBackendClean(res, logs)
				}
			case "config":
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				cfg, err := a.LoadSettings(ctx)
				cancel()
				if err == nil {
					app.HandleBackendConfig(cfg)
				}
			case "auto_status":
				app.HandleBackendAutoStatus(a.AutoCleanStatus(), ev.AutoReason, lastRequiresElevation)
			case "history_cleared":
				logs, _ := a.GetLogs(context.Background(), 100)
				app.HandleBackendHistoryCleared(logs)
			case "error":
				if ev.Error != "" {
					app.HandleBackendError(ev.Error)
				}
			}
		}
	}()
}

// StopBridge cancels backend event subscription without blocking the UI main
// thread (safe to call from OnWillQuit; full Shutdown runs off the main thread
// or after mygo.App.Run returns).
func (a *backendAdapter) StopBridge() {
	a.mu.Lock()
	unsub := a.unsub
	a.unsub = nil
	a.mu.Unlock()
	if unsub != nil {
		unsub()
	}
}

// Shutdown cleanly unsubscribes events, waits for the bridge goroutine, closes
// BackendService, and releases the single-instance mutex in the exact order
// required by docs/backend-api.md. Must not be called from the UI main thread
// while the event loop is still running.
func (a *backendAdapter) Shutdown() {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	unsub := a.unsub
	done := a.bridgeDone
	svc := a.svc
	inst := a.instance
	a.unsub = nil
	a.bridgeDone = nil
	a.svc = nil
	a.instance = nil
	a.mu.Unlock()

	if unsub != nil {
		unsub()
	}
	if done != nil {
		<-done
	}
	if svc != nil {
		service.Close(svc)
	}
	if inst != nil {
		_ = inst.Close()
	}
}

func (a *backendAdapter) GetMemorySnapshot(_ context.Context) (ui.MemorySnapshot, error) {
	svc, err := a.currentService()
	if err != nil {
		return ui.MemorySnapshot{}, err
	}
	stats, err := svc.Snapshot()
	if err != nil {
		return ui.MemorySnapshot{}, err
	}
	return toUISnapshot(stats), nil
}

func (a *backendAdapter) CleanMemory(ctx context.Context, req ui.CleanRequest) (ui.CleanResult, error) {
	svc, err := a.currentService()
	if err != nil {
		return ui.CleanResult{}, err
	}
	report, err := svc.Clean(ctx, uint32(req.Regions))
	if err != nil {
		return ui.CleanResult{}, err
	}
	return toUICleanResult(report, req.Source), nil
}

// LoadSettings returns the persisted config combined with the last cached
// startup options and UI sidecar preferences without blocking on Windows Task Scheduler.
func (a *backendAdapter) LoadSettings(_ context.Context) (ui.Settings, error) {
	svc, err := a.currentService()
	if err != nil {
		return ui.Settings{}, err
	}
	cfg := svc.Config()

	a.mu.RLock()
	startup := a.startup
	trayFreeGPU := a.sidecar.TrayFreeGPUOnHide
	a.mu.RUnlock()

	out := toUISettings(cfg, startup)
	out.General.TrayFreeGPUOnHide = trayFreeGPU
	return out, nil
}

// GetStartupOptions queries Windows Task Scheduler via backend ReadStartup
// (sharing in-flight queries and 30s TTL cache) and caches the result locally.
func (a *backendAdapter) GetStartupOptions(ctx context.Context) (ui.StartupOptions, error) {
	return a.readStartupOptions(ctx, false)
}

// RefreshStartupOptions forces a fresh Windows Task Scheduler query via
// backend RefreshStartup (bypassing the 30s TTL cache; used on user Retry).
func (a *backendAdapter) RefreshStartupOptions(ctx context.Context) (ui.StartupOptions, error) {
	return a.readStartupOptions(ctx, true)
}

func (a *backendAdapter) readStartupOptions(ctx context.Context, refresh bool) (ui.StartupOptions, error) {
	svc, err := a.currentService()
	if err != nil {
		if errors.Is(err, system.ErrTaskMismatch) {
			return ui.StartupOptions{}, fmt.Errorf("%w: %v", ui.ErrTaskMismatch, err)
		}
		return ui.StartupOptions{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	readCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		readCtx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	var opts system.StartupOptions
	if refresh {
		opts, err = svc.RefreshStartup(readCtx)
	} else {
		opts, err = svc.ReadStartup(readCtx)
	}
	if err != nil {
		if errors.Is(err, system.ErrTaskMismatch) {
			return ui.StartupOptions{}, fmt.Errorf("%w: %v", ui.ErrTaskMismatch, err)
		}
		return ui.StartupOptions{}, err
	}
	a.mu.Lock()
	a.startup = opts
	a.startupLoaded = true
	a.mu.Unlock()
	return ui.StartupOptions{
		AutoStart: opts.AutoStart,
		SkipUAC:   opts.SkipUAC,
	}, nil
}

func (a *backendAdapter) SaveSettings(_ context.Context, cfg ui.Settings) error {
	svc, err := a.currentService()
	if err != nil {
		return err
	}
	if err := svc.UpdateConfig(toStoreConfig(cfg)); err != nil {
		return err
	}
	a.mu.Lock()
	changed := a.sidecar.TrayFreeGPUOnHide != cfg.General.TrayFreeGPUOnHide
	if changed {
		a.sidecar.TrayFreeGPUOnHide = cfg.General.TrayFreeGPUOnHide
		err = a.saveSidecarLocked()
	}
	a.mu.Unlock()
	return err
}

func (a *backendAdapter) ResetSettings(ctx context.Context) (ui.Settings, error) {
	svc, err := a.currentService()
	if err != nil {
		return ui.Settings{}, err
	}
	def := store.DefaultConfig()
	if err := svc.UpdateConfig(def); err != nil {
		return ui.Settings{}, err
	}
	a.mu.Lock()
	if a.sidecar.TrayFreeGPUOnHide {
		a.sidecar.TrayFreeGPUOnHide = false
		_ = a.saveSidecarLocked()
	}
	a.mu.Unlock()
	return a.LoadSettings(ctx)
}

// GetPrivilegeStatus inspects the current process token via pure Win32 without
// invoking PowerShell or Task Scheduler.
func (a *backendAdapter) GetPrivilegeStatus(_ context.Context) ui.PrivilegeStatus {
	svc, err := a.currentService()
	if err != nil {
		return ui.PrivilegeStatus{ProcessIntegrity: "Unavailable"}
	}
	elevated, err := svc.IsElevated()
	if err != nil {
		return ui.PrivilegeStatus{CanElevate: true, ProcessIntegrity: "Unknown"}
	}

	a.mu.RLock()
	startupTaskActive := a.startup.SkipUAC
	a.mu.RUnlock()

	if elevated {
		return ui.PrivilegeStatus{
			IsAdmin:           true,
			CanElevate:        false,
			StartupTaskActive: startupTaskActive,
			ProcessIntegrity:  "High (Administrator)",
		}
	}
	return ui.PrivilegeStatus{
		IsAdmin:           false,
		CanElevate:        true,
		StartupTaskActive: startupTaskActive,
		MissingPrivileges: []string{"SeProfileSingleProcessPrivilege", "SeIncreaseQuotaPrivilege"},
		ProcessIntegrity:  "Medium (Standard User)",
	}
}

// RequestElevation delegates to the backend's unified service.RequestElevation
// entry point (which handles SkipUAC scheduled task confirmation, timeout
// fallback, and ShellExecuteExW UAC launch with -wait-pid).
// Only after service.RequestElevation returns nil does the old host shut down
// subscriptions, close BackendService, release the instance mutex, and quit.
func (a *backendAdapter) RequestElevation(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	a.mu.RLock()
	closed := a.closed
	svc := a.svc
	onQuit := a.onElevatedRelaunch
	reqFn := a.requestElevation
	a.mu.RUnlock()

	if closed || svc == nil {
		return service.ErrClosed
	}
	if reqFn == nil {
		reqFn = service.RequestElevation
	}

	if err := reqFn(ctx, svc); err != nil {
		switch {
		case errors.Is(err, service.ErrAlreadyElevated):
			return ui.ErrAlreadyElevated
		case errors.Is(err, system.ErrElevationCanceled), errors.Is(err, windows.ERROR_CANCELLED):
			return ui.ErrElevationCanceled
		default:
			return err
		}
	}

	// Replacement elevated process is confirmed running and waiting for this PID.
	// Tear down subscriptions, backend service, and session mutex off the UI
	// thread, then request a graceful exit.
	a.Shutdown()
	if onQuit != nil {
		onQuit()
	}
	return nil
}

func (a *backendAdapter) SetStartupEnabled(ctx context.Context, enabled bool, skipUAC bool) error {
	svc, err := a.currentService()
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	opts := system.StartupOptions{
		AutoStart: enabled,
		SkipUAC:   skipUAC,
	}
	if err := svc.ConfigureStartup(ctx, opts); err != nil {
		switch {
		case errors.Is(err, service.ErrStartupHintWrite):
			// Windows committed the task; invalidate adapter cache so the UI refreshes.
			a.mu.Lock()
			a.startupLoaded = false
			a.mu.Unlock()
			return fmt.Errorf("%w: %v", ui.ErrStartupHintWrite, err)
		case errors.Is(err, system.ErrTaskMismatch):
			return fmt.Errorf("%w: %v", ui.ErrTaskMismatch, err)
		default:
			return err
		}
	}
	a.mu.Lock()
	a.startup = opts
	a.startupLoaded = true
	a.mu.Unlock()
	return nil
}

func (a *backendAdapter) GetLogs(_ context.Context, limit int) ([]ui.CleanLogEntry, error) {
	svc, err := a.currentService()
	if err != nil {
		return nil, err
	}
	history := svc.History(0)
	entries := toUILogEntries(history)
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return entries, nil
}

func (a *backendAdapter) ClearLogs(_ context.Context) error {
	svc, err := a.currentService()
	if err != nil {
		return err
	}
	return svc.ClearHistory()
}

func (a *backendAdapter) AutoCleanStatus() ui.AutoCleanStatus {
	svc, err := a.currentService()
	if err != nil {
		return ui.AutoCleanStatus{}
	}
	st := svc.AutoCleanStatus()
	return ui.AutoCleanStatus{
		PausedUntil:          st.PausedUntil,
		PermissionPaused:     st.PermissionPaused,
		FullscreenSuppressed: st.FullscreenSuppressed,
	}
}

func (a *backendAdapter) PauseAutoClean(minutes int) error {
	svc, err := a.currentService()
	if err != nil {
		return err
	}
	return svc.PauseAutoClean(minutes)
}

func (a *backendAdapter) ResumeAutoClean() error {
	svc, err := a.currentService()
	if err != nil {
		return err
	}
	return svc.ResumeAutoClean()
}

func (a *backendAdapter) RecoveryNotices() []ui.RecoveryNotice {
	svc, err := a.currentService()
	if err != nil {
		return nil
	}
	raw := svc.RecoveryNotices()
	if len(raw) == 0 {
		return nil
	}
	out := make([]ui.RecoveryNotice, len(raw))
	for i, n := range raw {
		out[i] = ui.RecoveryNotice{
			File:       n.File,
			BackupPath: n.BackupPath,
			Warning:    n.Warning,
		}
	}
	return out
}

func (a *backendAdapter) DataDir() string {
	svc, err := a.currentService()
	if err == nil {
		if dir := svc.DataDir(); dir != "" {
			return dir
		}
	}
	return a.dataDir
}

func (a *backendAdapter) TopProcesses(ctx context.Context, limit int) ([]ui.ProcessMemory, error) {
	svc, err := a.currentService()
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	procs, err := svc.TopProcesses(ctx, limit)
	if err != nil {
		return nil, err
	}
	out := make([]ui.ProcessMemory, len(procs))
	for i, p := range procs {
		out[i] = ui.ProcessMemory{
			PID:             p.PID,
			Name:            p.Name,
			WorkingSetBytes: p.WorkingSetBytes,
			PrivateBytes:    p.PrivateBytes,
		}
	}
	return out, nil
}

// --- Type conversions between internal/backend and internal/ui ---

func toUIUsage(u memory.Usage) ui.MemoryUsage {
	return ui.MemoryUsage{
		Total:     u.Total,
		Used:      u.Used,
		Available: u.Available,
		Percent:   u.Percent,
	}
}

func toUISnapshot(s memory.Stats) ui.MemorySnapshot {
	ws := ui.WorkingSetStats{
		CurrentBytes: s.SystemWorkingSet.CurrentBytes,
		PeakBytes:    s.SystemWorkingSet.PeakBytes,
	}
	if ws.CurrentBytes == 0 && ws.PeakBytes == 0 {
		ws.CurrentBytes = s.SystemCache.Used
		ws.PeakBytes = s.SystemCache.Total
	}
	return ui.MemorySnapshot{
		Timestamp:        s.Timestamp,
		Physical:         toUIUsage(s.Physical),
		PageFile:         toUIUsage(s.PageFile),
		SystemWorkingSet: ws,
		SystemCache:      toUIUsage(s.SystemCache),
	}
}

func toUISettings(c store.Config, startup system.StartupOptions) ui.Settings {
	return ui.Settings{
		General: ui.GeneralConfig{
			LoadOnStartup:  startup.AutoStart,
			SkipUAC:        startup.SkipUAC,
			StartMinimized: c.General.StartMinimized,
			CloseToTray:    c.General.CloseToTray,
			AlwaysOnTop:    c.General.AlwaysOnTop,
			SingleInstance: c.General.SingleInstance,
			Theme:          ui.ThemeMode(c.General.Theme),
			Language:       ui.Language(c.General.Language),
		},
		Regions: ui.RegionMask(c.Regions),
		Auto: ui.AutoCleanConfig{
			PauseOnFullscreen: c.Auto.PauseOnFullscreen,
			ThresholdEnabled:  c.Auto.ThresholdEnabled,
			ThresholdPercent:  c.Auto.ThresholdPercent,
			IntervalEnabled:   c.Auto.IntervalEnabled,
			IntervalMinutes:   c.Auto.IntervalMinutes,
			CooldownSeconds:   c.Auto.CooldownSeconds,
		},
		Hotkey: ui.HotkeyConfig{
			Enabled:    c.Hotkey.Enabled,
			Modifiers:  c.Hotkey.Modifiers,
			VirtualKey: c.Hotkey.VirtualKey,
		},
		ConfirmClean:   c.ConfirmClean,
		Notifications:  c.Notifications,
		Logging:        c.Logging,
		WarningPercent: c.WarningPercent,
		DangerPercent:  c.DangerPercent,
		Tray: ui.TrayStyleConfig{
			ShowPercent:       c.Tray.ShowPercent,
			UseColors:         c.Tray.UseColors,
			TextColor:         c.Tray.TextColor,
			BackgroundColor:   c.Tray.BackgroundColor,
			NormalColor:       c.Tray.NormalColor,
			WarningColor:      c.Tray.WarningColor,
			DangerColor:       c.Tray.DangerColor,
			TransparentBg:     c.Tray.TransparentBg,
			RoundedCorners:    c.Tray.RoundedCorners,
			CornerRadius:      c.Tray.CornerRadius,
			ShowBorder:        c.Tray.ShowBorder,
			FontStyle:         ui.TrayFontStyle(c.Tray.FontStyle),
			RefreshIntervalMs: c.Tray.RefreshIntervalMs,
			LeftClickAction:   ui.TrayAction(c.Tray.LeftClickAction),
			DoubleClickAction: ui.TrayAction(c.Tray.DoubleClickAction),
			MiddleClickAction: ui.TrayAction(c.Tray.MiddleClickAction),
		},
	}
}

func toStoreConfig(s ui.Settings) store.Config {
	return store.Config{
		General: store.GeneralConfig{
			StartMinimized: s.General.StartMinimized,
			CloseToTray:    s.General.CloseToTray,
			AlwaysOnTop:    s.General.AlwaysOnTop,
			SingleInstance: s.General.SingleInstance,
			Theme:          string(s.General.Theme),
			Language:       string(s.General.Language),
		},
		Regions: memory.Region(s.Regions),
		Auto: store.AutoConfig{
			PauseOnFullscreen: s.Auto.PauseOnFullscreen,
			ThresholdEnabled:  s.Auto.ThresholdEnabled,
			ThresholdPercent:  s.Auto.ThresholdPercent,
			IntervalEnabled:   s.Auto.IntervalEnabled,
			IntervalMinutes:   s.Auto.IntervalMinutes,
			CooldownSeconds:   s.Auto.CooldownSeconds,
		},
		Tray: store.TrayConfig{
			ShowPercent:       s.Tray.ShowPercent,
			UseColors:         s.Tray.UseColors,
			NormalColor:       s.Tray.NormalColor,
			WarningColor:      s.Tray.WarningColor,
			DangerColor:       s.Tray.DangerColor,
			TextColor:         s.Tray.TextColor,
			BackgroundColor:   s.Tray.BackgroundColor,
			TransparentBg:     s.Tray.TransparentBg,
			RoundedCorners:    s.Tray.RoundedCorners,
			CornerRadius:      s.Tray.CornerRadius,
			ShowBorder:        s.Tray.ShowBorder,
			FontStyle:         string(s.Tray.FontStyle),
			RefreshIntervalMs: s.Tray.RefreshIntervalMs,
			LeftClickAction:   string(s.Tray.LeftClickAction),
			DoubleClickAction: string(s.Tray.DoubleClickAction),
			MiddleClickAction: string(s.Tray.MiddleClickAction),
		},
		WarningPercent: s.WarningPercent,
		DangerPercent:  s.DangerPercent,
		Hotkey: store.HotkeyConfig{
			Enabled:    s.Hotkey.Enabled,
			Modifiers:  s.Hotkey.Modifiers,
			VirtualKey: s.Hotkey.VirtualKey,
		},
		ConfirmClean:  s.ConfirmClean,
		Notifications: s.Notifications,
		Logging:       s.Logging,
	}
}

func sourceFromTrigger(trigger string) ui.CleanSource {
	switch trigger {
	case "threshold":
		return ui.CleanSourceThreshold
	case "interval":
		return ui.CleanSourceInterval
	case "tray":
		return ui.CleanSourceTray
	case "hotkey":
		return ui.CleanSourceHotkey
	default:
		return ui.CleanSourceManual
	}
}

func toUICleanResult(rep service.CleanReport, preferredSource ui.CleanSource) ui.CleanResult {
	r := rep.Result
	src := sourceFromTrigger(r.Trigger)
	if r.Trigger == "manual" && preferredSource != "" {
		src = preferredSource
	}

	var denied, adminRequired, privNotHeld, accessDenied, unsupported ui.RegionMask
	var failedCount int
	var partial []string
	if r.BeforeError != "" {
		partial = append(partial, "before snapshot: "+r.BeforeError)
	}
	if r.AfterError != "" {
		partial = append(partial, "after snapshot: "+r.AfterError)
	}
	for _, item := range r.Items {
		if item.Status == "ok" {
			continue
		}
		mask := ui.RegionMask(item.Region)
		switch item.Status {
		case "denied":
			denied |= mask
			switch item.Error {
			case service.ReasonAdminRequired:
				adminRequired |= mask
			case service.ReasonPrivilegeNotHeld:
				privNotHeld |= mask
			default:
				accessDenied |= mask
			}
		case "unsupported":
			unsupported |= mask
		default:
			failedCount++
		}
		detail := item.Status
		if item.Error != "" {
			detail += ": " + item.Error
		}
		partial = append(partial, fmt.Sprintf("%s (%s)", regionShortName(item.Region), detail))
	}
	if rep.Warning != "" {
		partial = append(partial, rep.Warning)
	}

	ts := r.StartedAt.Local()
	if ts.IsZero() {
		ts = time.Now()
	}

	outcome := rep.Outcome
	if outcome == "" {
		outcome = service.BatchOutcome(r.Items)
	}

	return ui.CleanResult{
		Outcome:                 outcome,
		Timestamp:               ts,
		Source:                  src,
		Regions:                 ui.RegionMask(r.Regions),
		RequiresElevation:       rep.RequiresElevation,
		DeniedRegions:           denied,
		AdminRequiredRegions:    adminRequired,
		PrivilegeNotHeldRegions: privNotHeld,
		AccessDeniedRegions:     accessDenied,
		UnsupportedRegions:      unsupported,
		FailedCount:             failedCount,
		Before:                  toUISnapshot(r.Before),
		After:                   toUISnapshot(r.After),
		ReleasedBytes:           r.FreedBytes,
		ComparisonUnavailable:   r.BeforeError != "" || r.AfterError != "",
		Duration:                r.Duration,
		PartialErrors:           partial,
	}
}

func toUILogEntries(history []store.CleanResult) []ui.CleanLogEntry {
	out := make([]ui.CleanLogEntry, 0, len(history))
	for i, r := range history {
		var issues []string
		if r.BeforeError != "" || r.AfterError != "" {
			issues = append(issues, "comparison unavailable")
		}
		for _, item := range r.Items {
			if item.Status != "ok" {
				reason := item.Status
				if item.Status == "denied" && item.Error != "" {
					reason = item.Error
				}
				issues = append(issues, fmt.Sprintf("%s: %s", regionShortName(item.Region), reason))
			}
		}
		id := r.StartedAt.UnixNano()
		if id == 0 {
			id = int64(i + 1)
		}
		outcome := service.BatchOutcome(r.Items)
		out = append(out, ui.CleanLogEntry{
			ID:            id,
			Outcome:       outcome,
			Timestamp:     r.StartedAt.Local(),
			Source:        sourceFromTrigger(r.Trigger),
			Regions:       ui.RegionMask(r.Regions),
			BeforePercent: r.Before.Physical.Percent,
			AfterPercent:  r.After.Physical.Percent,
			ReleasedBytes: r.FreedBytes,
			Success:       outcome == service.OutcomeSucceeded && len(issues) == 0,
			Message:       strings.Join(issues, "; "),
		})
	}
	return out
}

func regionShortName(r memory.Region) string {
	switch r {
	case memory.WorkingSet:
		return "Working Set"
	case memory.SystemFileCache:
		return "System File Cache"
	case memory.StandbyList:
		return "Standby List"
	case memory.LowPriorityStandbyList:
		return "Standby List (Low)"
	case memory.ModifiedPageList:
		return "Modified Page List"
	case memory.ModifiedFileCache:
		return "Modified File Cache"
	case memory.RegistryCache:
		return "Registry Cache"
	case memory.CombineMemoryLists:
		return "Combine Memory Lists"
	default:
		return fmt.Sprintf("Region(%#x)", uint32(r))
	}
}

// isAlreadyRunningError checks whether err represents an existing instance lock.
func isAlreadyRunningError(err error) bool {
	return errors.Is(err, system.ErrAlreadyRunning)
}
