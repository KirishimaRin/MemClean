//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"memclean/internal/backend/memory"
	"memclean/internal/backend/service"
	"memclean/internal/backend/store"
	"memclean/internal/backend/system"
	"memclean/internal/ui"
)

func TestBackendAdapterConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	svc, err := service.Open(dir)
	if err != nil {
		t.Fatalf("service.Open: %v", err)
	}
	adapter, err := newBackendAdapter(dir, svc, nil)
	if err != nil {
		service.Close(svc)
		t.Fatalf("newBackendAdapter: %v", err)
	}
	defer adapter.Shutdown()

	ctx := context.Background()
	cfg, err := adapter.LoadSettings(ctx)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("initial settings invalid: %v", err)
	}

	// Mutate both backend-core and UI-facing fields (including PauseOnFullscreen & sidecar TrayFreeGPUOnHide).
	if !cfg.Auto.PauseOnFullscreen {
		t.Fatalf("expected PauseOnFullscreen default true")
	}
	cfg.General.AlwaysOnTop = true
	cfg.General.StartMinimized = true
	cfg.General.TrayFreeGPUOnHide = true
	cfg.General.Theme = ui.ThemeDark
	cfg.General.Language = ui.LangEnUS
	cfg.Regions = ui.RegionWorkingSet | ui.RegionCombineMemoryLists
	cfg.Auto.PauseOnFullscreen = false
	cfg.Auto.ThresholdEnabled = true
	cfg.Auto.ThresholdPercent = 84
	cfg.Auto.IntervalEnabled = true
	cfg.Auto.IntervalMinutes = 15
	cfg.WarningPercent = 70
	cfg.DangerPercent = 88
	cfg.Tray.TransparentBg = true
	cfg.Tray.ShowBorder = true
	cfg.Tray.CornerRadius = 9
	cfg.Tray.FontStyle = ui.TrayFontCompactMono
	cfg.Tray.RefreshIntervalMs = 500
	cfg.Tray.LeftClickAction = ui.TrayActionCleanNow
	cfg.Tray.DoubleClickAction = ui.TrayActionToggleMain
	cfg.Tray.MiddleClickAction = ui.TrayActionLogs
	cfg.ConfirmClean = false

	if err := adapter.SaveSettings(ctx, cfg); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	reloaded, err := adapter.LoadSettings(ctx)
	if err != nil {
		t.Fatalf("LoadSettings after save: %v", err)
	}
	if !reloaded.General.AlwaysOnTop || !reloaded.General.StartMinimized || !reloaded.General.TrayFreeGPUOnHide ||
		reloaded.General.Theme != ui.ThemeDark || reloaded.General.Language != ui.LangEnUS {
		t.Fatalf("general settings mismatch: %+v", reloaded.General)
	}
	// Verify sidecar TrayFreeGPUOnHide reloads across a fresh adapter instance.
	adapterReloaded, err := newBackendAdapter(dir, svc, nil)
	if err != nil {
		t.Fatalf("newBackendAdapter sidecar reload: %v", err)
	}
	reloaded2, err := adapterReloaded.LoadSettings(ctx)
	if err != nil || !reloaded2.General.TrayFreeGPUOnHide {
		t.Fatalf("expected TrayFreeGPUOnHide=true after adapter reload, got %+v err=%v", reloaded2.General, err)
	}
	if reloaded.Regions != cfg.Regions || reloaded.Auto.PauseOnFullscreen ||
		reloaded.Auto.ThresholdPercent != 84 || reloaded.Auto.IntervalMinutes != 15 {
		t.Fatalf("memory/auto settings mismatch: %+v / %+v", reloaded.Regions, reloaded.Auto)
	}
	if !reloaded.Tray.TransparentBg || !reloaded.Tray.ShowBorder ||
		reloaded.Tray.CornerRadius != 9 || reloaded.Tray.FontStyle != ui.TrayFontCompactMono ||
		reloaded.Tray.RefreshIntervalMs != 500 || reloaded.Tray.MiddleClickAction != ui.TrayActionLogs {
		t.Fatalf("tray settings mismatch: %+v", reloaded.Tray)
	}

	reset, err := adapter.ResetSettings(ctx)
	if err != nil {
		t.Fatalf("ResetSettings: %v", err)
	}
	if reset.General.AlwaysOnTop || reset.General.TrayFreeGPUOnHide || !reset.Auto.PauseOnFullscreen ||
		reset.Regions != ui.RegionRecommended || reset.WarningPercent != 75 {
		t.Fatalf("unexpected reset defaults: %+v", reset)
	}
}

func TestBackendAdapterSnapshotCleanAndClearLogsSidecar(t *testing.T) {
	dir := t.TempDir()
	svc, err := service.Open(dir)
	if err != nil {
		t.Fatalf("service.Open: %v", err)
	}
	adapter, err := newBackendAdapter(dir, svc, nil)
	if err != nil {
		service.Close(svc)
		t.Fatalf("newBackendAdapter: %v", err)
	}
	defer adapter.Shutdown()

	ctx := context.Background()
	snap, err := adapter.GetMemorySnapshot(ctx)
	if err != nil {
		t.Fatalf("GetMemorySnapshot: %v", err)
	}
	if snap.Physical.Total == 0 {
		t.Fatalf("expected non-zero physical memory total")
	}

	// Execute a real low-impact cleaning pass (low-priority standby list) and check log recording.
	res, err := adapter.CleanMemory(ctx, ui.CleanRequest{
		Regions: ui.RegionLowPriorityStandbyList,
		Source:  ui.CleanSourceManual,
	})
	if err != nil {
		t.Fatalf("CleanMemory: %v", err)
	}
	if res.Regions != ui.RegionLowPriorityStandbyList {
		t.Fatalf("unexpected result regions: %v", res.Regions)
	}

	logs, err := adapter.GetLogs(ctx, 20)
	if err != nil {
		t.Fatalf("GetLogs: %v", err)
	}
	if len(logs) == 0 {
		t.Fatalf("expected at least 1 recorded clean log entry")
	}

	// Clear logs physically via backend ClearHistory and confirm empty across adapter reload.
	if err := adapter.ClearLogs(ctx); err != nil {
		t.Fatalf("ClearLogs: %v", err)
	}
	if len(svc.History(0)) != 0 {
		t.Fatalf("expected backend physical history to be empty after ClearLogs")
	}
	afterClear, err := adapter.GetLogs(ctx, 20)
	if err != nil {
		t.Fatalf("GetLogs after clear: %v", err)
	}
	if len(afterClear) != 0 {
		t.Fatalf("expected 0 logs after ClearLogs, got %d", len(afterClear))
	}

	// Re-create adapter on same dir to verify physical clear persists.
	adapter2, err := newBackendAdapter(dir, svc, nil)
	if err != nil {
		t.Fatalf("newBackendAdapter reload: %v", err)
	}
	reloadedLogs, err := adapter2.GetLogs(ctx, 20)
	if err != nil {
		t.Fatalf("GetLogs reloaded: %v", err)
	}
	if len(reloadedLogs) != 0 {
		t.Fatalf("expected physically cleared logs to stay empty after reload, got %d", len(reloadedLogs))
	}

	// Verify PauseAutoClean / ResumeAutoClean, DataDir, and on-demand TopProcesses(5).
	if adapter.DataDir() == "" {
		t.Fatalf("expected non-empty DataDir")
	}
	if err := adapter.PauseAutoClean(15); err != nil {
		t.Fatalf("PauseAutoClean: %v", err)
	}
	if st := adapter.AutoCleanStatus(); st.PausedUntil.IsZero() {
		t.Fatalf("expected PausedUntil set after PauseAutoClean(15)")
	}
	if err := adapter.ResumeAutoClean(); err != nil {
		t.Fatalf("ResumeAutoClean: %v", err)
	}
	if st := adapter.AutoCleanStatus(); !st.PausedUntil.IsZero() {
		t.Fatalf("expected PausedUntil cleared after ResumeAutoClean")
	}
	procs, err := adapter.TopProcesses(ctx, 5)
	if err != nil {
		t.Fatalf("TopProcesses: %v", err)
	}
	if len(procs) == 0 || len(procs) > 5 {
		t.Fatalf("expected 1..5 top processes, got %d", len(procs))
	}
}

func TestToUICleanResultMapping(t *testing.T) {
	now := time.Now().UTC()
	rep := service.CleanReport{
		Outcome: service.OutcomeDenied,
		Result: store.CleanResult{
			StartedAt:  now,
			Trigger:    "threshold",
			Regions:    memory.WorkingSet | memory.SystemFileCache | memory.RegistryCache,
			Before:     memory.Stats{Physical: memory.Usage{Total: 1000, Used: 850, Available: 150, Percent: 85}},
			After:      memory.Stats{Physical: memory.Usage{Total: 1000, Used: 700, Available: 300, Percent: 70}},
			AfterError: "transient sample failure",
			FreedBytes: 0,
			Duration:   25 * time.Millisecond,
			Items: []store.RegionResult{
				{Region: memory.WorkingSet, Status: "denied", Error: service.ReasonAdminRequired},
				{Region: memory.SystemFileCache, Status: "denied", Error: service.ReasonPrivilegeNotHeld},
				{Region: memory.RegistryCache, Status: "denied", Error: service.ReasonAccessDenied},
			},
		},
		RequiresElevation: true,
		HistorySaved:      true,
		Warning:           "log append failed",
	}

	got := toUICleanResult(rep, ui.CleanSourceManual)
	if got.Outcome != ui.OutcomeDenied {
		t.Fatalf("expected Outcome=%q, got %q", ui.OutcomeDenied, got.Outcome)
	}
	if got.Source != ui.CleanSourceThreshold {
		t.Fatalf("expected trigger source threshold, got %q", got.Source)
	}
	if !got.ComparisonUnavailable {
		t.Fatalf("expected ComparisonUnavailable=true when AfterError is set")
	}
	if !got.RequiresElevation {
		t.Fatalf("expected RequiresElevation=true")
	}
	if !got.AdminRequiredRegions.Has(ui.RegionWorkingSet) ||
		!got.PrivilegeNotHeldRegions.Has(ui.RegionSystemFileCache) ||
		!got.AccessDeniedRegions.Has(ui.RegionRegistryCache) {
		t.Fatalf("unexpected reason region mapping: admin=%#x priv=%#x access=%#x",
			got.AdminRequiredRegions, got.PrivilegeNotHeldRegions, got.AccessDeniedRegions)
	}
	joined := strings.Join(got.PartialErrors, " | ")
	if !strings.Contains(joined, "Registry Cache (denied: access_denied)") ||
		!strings.Contains(joined, "log append failed") {
		t.Fatalf("unexpected PartialErrors: %q", joined)
	}
}

func TestRequestElevationHandoffAndCancel(t *testing.T) {
	dir := t.TempDir()
	svc, err := service.Open(dir)
	if err != nil {
		t.Fatalf("service.Open: %v", err)
	}
	adapter, err := newBackendAdapter(dir, svc, nil)
	if err != nil {
		service.Close(svc)
		t.Fatalf("newBackendAdapter: %v", err)
	}
	defer adapter.Shutdown()

	// 1. Already elevated: returns ui.ErrAlreadyElevated and keeps backend open.
	quitCalled := false
	adapter.onElevatedRelaunch = func() { quitCalled = true }
	adapter.requestElevation = func(context.Context, *service.BackendService) error {
		return service.ErrAlreadyElevated
	}
	if err := adapter.RequestElevation(context.Background()); !errors.Is(err, ui.ErrAlreadyElevated) {
		t.Fatalf("expected ErrAlreadyElevated, got %v", err)
	}
	if quitCalled {
		t.Fatalf("must not quit when already elevated")
	}

	// 2. User cancels UAC: returns ui.ErrElevationCanceled and keeps backend open.
	adapter.requestElevation = func(context.Context, *service.BackendService) error {
		return system.ErrElevationCanceled
	}
	if err := adapter.RequestElevation(context.Background()); !errors.Is(err, ui.ErrElevationCanceled) {
		t.Fatalf("expected ErrElevationCanceled, got %v", err)
	}
	if quitCalled {
		t.Fatalf("must not quit when user cancels UAC")
	}
	if _, err := adapter.GetMemorySnapshot(context.Background()); err != nil {
		t.Fatalf("backend should remain usable after UAC cancel: %v", err)
	}

	// 3. Generic failure (e.g. ERROR_CANCELLED wrapped or task error): keeps backend open.
	adapter.requestElevation = func(context.Context, *service.BackendService) error {
		return windows.ERROR_CANCELLED
	}
	if err := adapter.RequestElevation(context.Background()); !errors.Is(err, ui.ErrElevationCanceled) {
		t.Fatalf("expected ErrElevationCanceled for ERROR_CANCELLED, got %v", err)
	}

	// 4. Success: service stays alive during requestElevation, then closes cleanly before quit.
	var closedDuringReq bool
	adapter.requestElevation = func(_ context.Context, s *service.BackendService) error {
		_, err := s.Snapshot()
		closedDuringReq = errors.Is(err, service.ErrClosed)
		return nil
	}
	if err := adapter.RequestElevation(context.Background()); err != nil {
		t.Fatalf("RequestElevation approve: %v", err)
	}
	if closedDuringReq {
		t.Fatalf("backend must remain open while service.RequestElevation runs")
	}
	if !quitCalled {
		t.Fatalf("expected onElevatedRelaunch to be called after RequestElevation succeeds")
	}
	if _, err := adapter.GetMemorySnapshot(context.Background()); !errors.Is(err, service.ErrClosed) {
		t.Fatalf("expected backend to be closed after handoff, got %v", err)
	}
}

func TestBackendAdapterNonBlockingStartupReads(t *testing.T) {
	dir := t.TempDir()
	svc, err := service.Open(dir)
	if err != nil {
		t.Fatalf("service.Open: %v", err)
	}
	adapter, err := newBackendAdapter(dir, svc, nil)
	if err != nil {
		service.Close(svc)
		t.Fatalf("newBackendAdapter: %v", err)
	}
	defer adapter.Shutdown()

	ctx := context.Background()

	// LoadSettings and GetPrivilegeStatus must never spawn PowerShell / Task Scheduler.
	start := time.Now()
	if _, err := adapter.LoadSettings(ctx); err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	_ = adapter.GetPrivilegeStatus(ctx)
	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Fatalf("LoadSettings + GetPrivilegeStatus took %v, expected non-blocking <150ms", elapsed)
	}

	// Cached startup options must surface into LoadSettings & GetPrivilegeStatus.
	adapter.mu.Lock()
	adapter.startup = system.StartupOptions{AutoStart: true, SkipUAC: true}
	adapter.startupLoaded = true
	adapter.mu.Unlock()

	cfg, err := adapter.LoadSettings(ctx)
	if err != nil {
		t.Fatalf("LoadSettings with cached startup: %v", err)
	}
	if !cfg.General.LoadOnStartup || !cfg.General.SkipUAC {
		t.Fatalf("expected cached startup options in LoadSettings, got %+v", cfg.General)
	}
	priv := adapter.GetPrivilegeStatus(ctx)
	if !priv.StartupTaskActive {
		t.Fatalf("expected StartupTaskActive=true from cached startup options")
	}

	// Async GetStartupOptions (cached ReadStartup) and RefreshStartupOptions (forced RefreshStartup).
	// When the host already has a scheduled task bound to dist/memclean.exe, the temporary
	// test binary legitimately receives ui.ErrTaskMismatch.
	if _, err := adapter.GetStartupOptions(ctx); err != nil && !errors.Is(err, ui.ErrTaskMismatch) {
		t.Fatalf("GetStartupOptions: %v", err)
	}
	if _, err := adapter.RefreshStartupOptions(ctx); err != nil && !errors.Is(err, ui.ErrTaskMismatch) {
		t.Fatalf("RefreshStartupOptions: %v", err)
	}
}

func TestWindowsResourceSysoPresent(t *testing.T) {
	info, err := os.Stat("rsrc_windows_amd64.syso")
	if err != nil {
		t.Fatalf("expected embedded Windows resource rsrc_windows_amd64.syso: %v", err)
	}
	if info.Size() < 1024 {
		t.Fatalf("rsrc_windows_amd64.syso unexpectedly small: %d bytes", info.Size())
	}
}
