package ui

import (
	"bytes"
	"context"
	"image/png"
	"strconv"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
)

func TestFormatAndValidation(t *testing.T) {
	if got := FormatBytes(512); got != "512 B" {
		t.Fatalf("FormatBytes(512) = %q", got)
	}
	if got := FormatBytes(2 * 1024 * 1024 * 1024); got != "2.00 GB" {
		t.Fatalf("FormatBytes(2GiB) = %q", got)
	}

	// Verify friendly permission notices for all 3 backend reason codes & RequiresElevation.
	allDenied := FormatCleanNotice(CleanResult{
		Regions:              RegionWorkingSet | RegionSystemFileCache,
		RequiresElevation:    true,
		DeniedRegions:        RegionWorkingSet | RegionSystemFileCache,
		AdminRequiredRegions: RegionWorkingSet | RegionSystemFileCache,
	}, LangZhCN)
	if !strings.Contains(allDenied, "管理员重启") || strings.Contains(allDenied, "SeProfileSingleProcessPrivilege") {
		t.Fatalf("unexpected zh-CN admin_required notice: %q", allDenied)
	}
	partDenied := FormatCleanNotice(CleanResult{
		Regions:              RegionWorkingSet | RegionSystemFileCache | RegionLowPriorityStandbyList,
		RequiresElevation:    true,
		DeniedRegions:        RegionWorkingSet | RegionLowPriorityStandbyList,
		AdminRequiredRegions: RegionWorkingSet | RegionLowPriorityStandbyList,
	}, LangZhCN)
	if !strings.Contains(partDenied, "2 项清理区域") || !strings.Contains(partDenied, "工作集") {
		t.Fatalf("unexpected zh-CN partial admin_required notice: %q", partDenied)
	}
	privNotHeld := FormatCleanNotice(CleanResult{
		Regions:                 RegionWorkingSet | RegionSystemFileCache,
		RequiresElevation:       false,
		DeniedRegions:           RegionWorkingSet,
		PrivilegeNotHeldRegions: RegionWorkingSet,
	}, LangZhCN)
	if !strings.Contains(privNotHeld, "组策略") || strings.Contains(privNotHeld, "管理员重启") {
		t.Fatalf("privilege_not_held must guide policy check without restart loop: %q", privNotHeld)
	}
	accessDenied := FormatCleanNotice(CleanResult{
		Regions:             RegionRegistryCache,
		RequiresElevation:   false,
		DeniedRegions:       RegionRegistryCache,
		AccessDeniedRegions: RegionRegistryCache,
	}, LangEnUS)
	if !strings.Contains(accessDenied, "System denied access") || strings.Contains(accessDenied, "Restart as Admin") {
		t.Fatalf("access_denied must not prompt admin restart when RequiresElevation=false: %q", accessDenied)
	}
	rawFallback := FormatUserError("enable SeProfileSingleProcessPrivilege: Not all privileges or groups referenced are assigned to the caller.", LangEnUS)
	if !strings.Contains(rawFallback, "Restart as Admin") || strings.Contains(rawFallback, "SeProfileSingleProcessPrivilege") {
		t.Fatalf("unexpected en-US sanitized permission error: %q", rawFallback)
	}
	if got := ClassifyLevel(74.4, 75, 90); got != LevelNormal {
		t.Fatalf("expected Normal, got %v", got)
	}
	if got := ClassifyLevel(75.0, 75, 90); got != LevelWarning {
		t.Fatalf("expected Warning, got %v", got)
	}
	if got := ClassifyLevel(90.0, 75, 90); got != LevelDanger {
		t.Fatalf("expected Danger, got %v", got)
	}

	acc := FormatHotkeyAccelerator(HotkeyConfig{Enabled: true, Modifiers: ModControl | ModShift, VirtualKey: 0x70})
	if acc != "Ctrl+Shift+F1" {
		t.Fatalf("FormatHotkeyAccelerator = %q", acc)
	}

	cfg := DefaultSettings()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("DefaultSettings().Validate() failed: %v", err)
	}
	cfg.WarningPercent = 90
	cfg.DangerPercent = 80
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected error when warning >= danger")
	}
	cfg = DefaultSettings()
	cfg.Regions = 0
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected error when no regions selected")
	}
}

func TestTrayIconRasterizer(t *testing.T) {
	st := DefaultSettings().Tray
	for _, tc := range []struct {
		name        string
		pct         int
		size        int
		transparent bool
		rounded     bool
		border      bool
		font        TrayFontStyle
	}{
		{"default_minimal_transparent", 42, 32, true, true, false, TrayFontBoldSans},
		{"small_16px_taskbar", 68, 16, true, true, false, TrayFontBoldSans},
		{"normal_solid", 42, 32, false, true, false, TrayFontBoldSans},
		{"warning_border", 82, 32, false, true, true, TrayFontCompactMono},
		{"danger_100", 100, 32, false, false, true, TrayFontClassic},
		{"transparent_dark_all_digits", 97, 32, true, false, false, TrayFontCompactMono},
		{"zero_pct", 0, 24, true, true, false, TrayFontBoldSans},
	} {
		t.Run(tc.name, func(t *testing.T) {
			style := st
			style.TransparentBg = tc.transparent
			style.RoundedCorners = tc.rounded
			style.ShowBorder = tc.border
			style.FontStyle = tc.font

			pngBytes, err := RenderTrayIconPNG(TrayRenderInput{
				Percent:        tc.pct,
				WarningPercent: 75,
				DangerPercent:  90,
				TaskbarDark:    true,
				Style:          style,
				Size:           tc.size,
			})
			if err != nil {
				t.Fatalf("RenderTrayIconPNG failed: %v", err)
			}
			img, err := png.Decode(bytes.NewReader(pngBytes))
			if err != nil {
				t.Fatalf("png.Decode failed: %v", err)
			}
			if img.Bounds().Dx() != tc.size || img.Bounds().Dy() != tc.size {
				t.Fatalf("unexpected bounds: %v", img.Bounds())
			}

			// Ensure image is non-empty (has opaque pixels).
			nonEmpty := 0
			for y := 0; y < tc.size; y++ {
				for x := 0; x < tc.size; x++ {
					_, _, _, a := img.At(x, y).RGBA()
					if a > 0 {
						nonEmpty++
					}
				}
			}
			if nonEmpty == 0 {
				t.Fatalf("rendered icon has no visible pixels")
			}
		})
	}
}

func TestStoreAutoCleanHysteresis(t *testing.T) {
	cfg := DefaultSettings()
	cfg.Auto.ThresholdEnabled = true
	cfg.Auto.ThresholdPercent = 80
	cfg.Auto.CooldownSeconds = 60

	store := NewStore(cfg)
	store.Update(func(s *StoreState) {
		s.Snapshot.Physical.Percent = 85
	})

	now := time.Now()
	src, ok := store.EvaluateAutoClean(now)
	if !ok || src != CleanSourceThreshold {
		t.Fatalf("expected initial threshold trigger, got (%q, %v)", src, ok)
	}

	// Still above threshold after cooldown -> disarmed by 5-point hysteresis.
	if _, ok := store.EvaluateAutoClean(now.Add(2 * time.Minute)); ok {
		t.Fatalf("expected disarmed trigger while usage stays >= threshold")
	}

	// Drops below 75% -> re-arms.
	store.Update(func(s *StoreState) { s.Snapshot.Physical.Percent = 72 })
	if _, ok := store.EvaluateAutoClean(now.Add(3 * time.Minute)); ok {
		t.Fatalf("should not trigger below threshold")
	}

	// Rises back above 80% -> triggers again.
	store.Update(func(s *StoreState) { s.Snapshot.Physical.Percent = 83 })
	src, ok = store.EvaluateAutoClean(now.Add(4 * time.Minute))
	if !ok || src != CleanSourceThreshold {
		t.Fatalf("expected re-armed threshold trigger, got (%q, %v)", src, ok)
	}
}

func TestMainViewHeadlessInteraction(t *testing.T) {
	svc := NewMockService(false)
	cfg := DefaultSettings()
	cfg.General.Language = LangEnUS
	_ = svc.SaveSettings(context.Background(), cfg)

	store := NewStore(cfg)
	snap, _ := svc.GetMemorySnapshot(context.Background())
	store.Update(func(s *StoreState) {
		s.Snapshot = snap
		s.Privilege = svc.GetPrivilegeStatus(context.Background())
	})

	cleaned := false
	dontAskRecorded := false
	pinned := false
	settingsOpened := false
	settingsClosed := false
	var mv *MainView
	sv := NewSettingsView(store, SettingsViewActions{
		OnBack: func() {
			if mv != nil {
				mv.ShowMonitorPage()
			}
		},
	})
	mv = NewMainView(store, sv, MainViewActions{
		OnRequestClean: func(src CleanSource) {
			mv.ConfirmSource = src
			mv.ConfirmOpen = true
		},
		OnToggleAlwaysTop: func(on bool) {
			pinned = on
			store.Update(func(s *StoreState) { s.Settings.General.AlwaysOnTop = on })
		},
		OnOpenSettings: func() {
			settingsOpened = true
			mv.ShowSettingsPage()
		},
		OnCloseSettings: func() {
			settingsClosed = true
		},
		OnConfirmClean: func(dontAsk bool) {
			cleaned = true
			dontAskRecorded = dontAsk
			res, err := svc.CleanMemory(context.Background(), CleanRequest{
				Regions: store.State().Settings.Regions,
				Source:  CleanSourceManual,
			})
			if err == nil {
				logs, _ := svc.GetLogs(context.Background(), 20)
				store.Update(func(s *StoreState) {
					s.Snapshot = res.After
					s.LastClean = &res
					s.Logs = logs
				})
			}
		},
	})

	tt := mui.NewTester(mv.View, 430, 435)
	// Simulate Windows 11 hidden title bar reserving space on the right for Min/Close.
	tt.SetTitleBar(mui.TitleBar{Height: 36, Right: 92, Bottom: 36})

	for _, expected := range []string{"MemClean", "Physical Memory", "Page File", "System Working Set", "Clean memory", "Restart as Admin"} {
		if !tt.HasText(expected) {
			t.Fatalf("main view missing %q; rendered texts: %q", expected, tt.Texts())
		}
	}

	// Test integrated title bar icon actions: pin, embedded settings page, and back.
	if err := tt.Click("Always on top"); err != nil {
		t.Fatalf("click title bar pin: %v", err)
	}
	if !pinned {
		t.Fatalf("expected OnToggleAlwaysTop(true)")
	}
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("click title bar settings: %v", err)
	}
	if !settingsOpened || !mv.InSettings() {
		t.Fatalf("expected single-window navigation into embedded Settings")
	}
	if !tt.HasText("Startup & Elevation") || !tt.HasText("Save") {
		t.Fatalf("embedded settings page did not render; texts: %q", tt.Texts())
	}

	// Modify draft and navigate back -> re-enter settings must preserve draft.
	if err := tt.Click("Start minimized to system tray"); err != nil {
		t.Fatalf("toggle StartMinimized in embedded settings: %v", err)
	}
	if !sv.HasUnsavedChanges() || !tt.HasText("Unsaved") {
		t.Fatalf("expected Unsaved badge after editing draft; texts: %q", tt.Texts())
	}
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click title bar Back: %v", err)
	}
	if !settingsClosed || mv.InSettings() {
		t.Fatalf("expected navigation back to Monitor page")
	}

	// Re-open settings: unsaved draft must remain intact.
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("re-click Settings: %v", err)
	}
	if !sv.HasUnsavedChanges() || !sv.draft.General.StartMinimized {
		t.Fatalf("expected unsaved draft to be preserved across Monitor <-> Settings switch")
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	if mv.InSettings() || sv.HasUnsavedChanges() {
		t.Fatalf("expected Cancel to discard draft and return to Monitor")
	}

	if err := tt.Click("Clean memory"); err != nil {
		t.Fatalf("click Clean memory: %v", err)
	}
	if !mv.ConfirmOpen || !tt.HasText("Don't ask again") {
		t.Fatalf("confirmation modal did not open; texts: %q", tt.Texts())
	}

	if err := tt.Click("Don't ask again"); err != nil {
		t.Fatalf("click Don't ask again: %v", err)
	}
	if err := tt.Click("Clean now"); err != nil {
		t.Fatalf("click Clean now: %v", err)
	}
	if !cleaned || !dontAskRecorded {
		t.Fatalf("expected cleaned=true dontAsk=true, got cleaned=%v dontAsk=%v", cleaned, dontAskRecorded)
	}

	// Verify logs modal opens from integrated title bar icon button.
	if err := tt.Click("Log"); err != nil {
		t.Fatalf("click title bar Log: %v", err)
	}
	if !mv.LogsOpen || !tt.HasText("Cleaning Log") {
		t.Fatalf("logs modal did not open")
	}
}

func TestSettingsViewTabsAndApply(t *testing.T) {
	cfg := DefaultSettings()
	cfg.General.Language = LangEnUS
	store := NewStore(cfg)

	var applied *Settings
	var savedStartupChanged bool
	var saveErr error
	retriedStartup := false
	rebindCalled := false
	var rebindAuto, rebindSkip bool
	sv := NewSettingsView(store, SettingsViewActions{
		OnSave: func(c Settings, startupChanged bool) error {
			if saveErr != nil {
				return saveErr
			}
			cp := c
			applied = &cp
			savedStartupChanged = startupChanged
			store.Update(func(s *StoreState) { s.Settings = cp })
			return nil
		},
		OnRetryStartup: func() {
			retriedStartup = true
		},
		OnRebindStartup: func(autoStart bool, skipUAC bool) error {
			rebindCalled = true
			rebindAuto = autoStart
			rebindSkip = skipUAC
			return nil
		},
	})
	mv := NewMainView(store, sv, MainViewActions{})
	mv.ShowSettingsPage()

	tt := mui.NewTester(mv.View, 430, 435)
	tt.SetTitleBar(mui.TitleBar{Height: 36, Right: 92, Bottom: 36})

	if !tt.HasText("Startup & Elevation") || !tt.HasText("Works from portable folders") {
		t.Fatalf("General tab or portable Skip-UAC note not visible; texts: %q", tt.Texts())
	}
	if !tt.HasText("Deep tray memory saver") {
		t.Fatalf("expected optional tray memory saver checkbox; texts: %q", tt.Texts())
	}

	// Verify async startup 3-state UI: Loading -> Error (generic & mismatch) -> Ready (SyncStartupFromStore).
	store.Update(func(s *StoreState) { s.StartupLoadState = StartupLoadLoading })
	tt.Frame()
	if !tt.HasText("Checking Windows Task Scheduler") {
		t.Fatalf("expected startup loading notice; texts: %q", tt.Texts())
	}
	store.Update(func(s *StoreState) {
		s.StartupLoadState = StartupLoadError
		s.StartupLoadErr = "access denied"
		s.StartupTaskMismatch = false
	})
	tt.Frame()
	if !tt.HasText("Could not read startup task status.") {
		t.Fatalf("expected startup error notice; texts: %q", tt.Texts())
	}
	if err := tt.Click("Retry"); err != nil {
		t.Fatalf("click Retry startup: %v", err)
	}
	if !retriedStartup {
		t.Fatalf("expected OnRetryStartup to be called")
	}

	// Verify ErrTaskMismatch recovery controls in Administrator mode.
	store.Update(func(s *StoreState) {
		s.StartupLoadState = StartupLoadError
		s.StartupTaskMismatch = true
		s.Privilege.IsAdmin = true
	})
	tt.Frame()
	if !tt.HasText("Rebind current") || !tt.HasText("Remove old task") {
		t.Fatalf("expected mismatch recovery actions for admin; texts: %q", tt.Texts())
	}
	if err := tt.Click("Rebind current"); err != nil {
		t.Fatalf("click Rebind current: %v", err)
	}
	if !rebindCalled || rebindAuto || !rebindSkip {
		t.Fatalf("expected OnRebindStartup(false, true), got called=%v auto=%v skip=%v", rebindCalled, rebindAuto, rebindSkip)
	}

	store.Update(func(s *StoreState) {
		s.StartupLoadState = StartupLoadReady
		s.StartupLoadErr = ""
		s.StartupTaskMismatch = false
		s.Settings.General.LoadOnStartup = true
		s.Settings.General.SkipUAC = true
	})
	sv.SyncStartupFromStore(StartupOptions{AutoStart: true, SkipUAC: true})
	if !sv.draft.General.LoadOnStartup || !sv.draft.General.SkipUAC {
		t.Fatalf("SyncStartupFromStore should update clean draft")
	}
	// Mark startup dirty and confirm SyncStartupFromStore does NOT clobber user edit.
	sv.draft.General.LoadOnStartup = false
	sv.startupDirty = true
	sv.SyncStartupFromStore(StartupOptions{AutoStart: true, SkipUAC: false})
	if sv.draft.General.LoadOnStartup {
		t.Fatalf("SyncStartupFromStore must not overwrite dirty startup edits")
	}

	// Switch to Memory tab
	if err := tt.Click("Memory"); err != nil {
		t.Fatalf("click Memory tab: %v", err)
	}
	if !tt.HasText("Memory Cleaning Areas") || !tt.HasText("Combine Memory Lists") {
		t.Fatalf("Memory tab regions missing; texts: %q", tt.Texts())
	}

	// Switch to Appearance tab (on-demand preview bitmaps created here)
	if err := tt.Click("Appearance"); err != nil {
		t.Fatalf("click Appearance tab: %v", err)
	}
	if !tt.HasText("Live Tray Icon Preview") || !tt.HasText("Transparent background") {
		t.Fatalf("Appearance tab content missing; texts: %q", tt.Texts())
	}
	if sv.previewNormalD == nil || sv.previewKey == "" {
		t.Fatalf("expected Appearance tab to lazily allocate preview bitmaps")
	}

	// Leaving Appearance tab must release preview bitmaps.
	if err := tt.Click("General"); err != nil {
		t.Fatalf("click General tab: %v", err)
	}
	if sv.previewNormalD != nil || sv.previewKey != "" {
		t.Fatalf("expected preview bitmaps to be released when leaving Appearance tab")
	}

	// Verify ErrStartupHintWrite shows friendly localized guidance and allows immediate retry Save.
	saveErr = ErrStartupHintWrite
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("click Save (hint write failure): %v", err)
	}
	if !tt.HasText("local Skip-UAC marker failed to sync") {
		t.Fatalf("expected friendly hint-write error; texts: %q", tt.Texts())
	}
	saveErr = nil
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("click Save (retry after hint failure): %v", err)
	}
	if applied == nil || !savedStartupChanged {
		t.Fatalf("expected OnSave(cfg, startupChanged=true), got applied=%v startupChanged=%v", applied != nil, savedStartupChanged)
	}

	// Verify default TrayFreeGPUOnHide=false and CLI override precedence on App.
	if DefaultSettings().General.TrayFreeGPUOnHide {
		t.Fatalf("TrayFreeGPUOnHide must default to false")
	}
	svc := NewMockService(false)
	appDefault := NewApp(svc, AppOptions{})
	if got := appDefault.effectiveTrayDestroyDelay(); got != 0 {
		t.Fatalf("default effectiveTrayDestroyDelay = %v, want 0", got)
	}
	appDefault.store.Update(func(s *StoreState) { s.Settings.General.TrayFreeGPUOnHide = true })
	if got := appDefault.effectiveTrayDestroyDelay(); got != defaultTrayDestroyDelay {
		t.Fatalf("enabled UI toggle effectiveTrayDestroyDelay = %v, want %v", got, defaultTrayDestroyDelay)
	}
	appCLIOverride := NewApp(svc, AppOptions{TrayDestroyOverride: true, TrayDestroyDelay: 2 * time.Second})
	if got := appCLIOverride.effectiveTrayDestroyDelay(); got != 2*time.Second {
		t.Fatalf("CLI override effectiveTrayDestroyDelay = %v, want 2s", got)
	}
	appCLIDisable := NewApp(svc, AppOptions{TrayDestroyOverride: true, DisableTrayDestroy: true})
	appCLIDisable.store.Update(func(s *StoreState) { s.Settings.General.TrayFreeGPUOnHide = true })
	if got := appCLIDisable.effectiveTrayDestroyDelay(); got != 0 {
		t.Fatalf("CLI disable override effectiveTrayDestroyDelay = %v, want 0", got)
	}

	// Verify simplified Chinese tab labels have no redundant English parentheticals.
	zh := StringsFor(LangZhCN)
	if zh.TabGeneral != "常规" || zh.TabMemory != "内存清理" || zh.TabAppearance != "外观与托盘" {
		t.Fatalf("unexpected zh-CN tab labels: %q / %q / %q", zh.TabGeneral, zh.TabMemory, zh.TabAppearance)
	}

	// Verify plain-text log export formatting
	out := FormatLogsPlainText([]CleanLogEntry{{
		ID:            1,
		Timestamp:     time.Date(2026, 12, 11, 15, 30, 0, 0, time.Local),
		Source:        CleanSourceManual,
		BeforePercent: 78,
		AfterPercent:  62,
		ReleasedBytes: 512 * 1024 * 1024,
		Success:       true,
	}}, LangEnUS)
	if !strings.Contains(out, "512.0 MB") || !strings.Contains(out, "78% -> 62%") {
		t.Fatalf("unexpected formatted log: %q", out)
	}
}

func TestSliderInputTwoWaySyncAndValidation(t *testing.T) {
	// Helper unit assertions
	if got := sanitizeDigits("a8b5!%"); got != "85" {
		t.Fatalf("sanitizeDigits = %q, want 85", got)
	}
	if got := parseClampedInt("", 42, 5, 3600); got != 42 {
		t.Fatalf("parseClampedInt empty = %d, want 42", got)
	}
	if got := parseClampedInt("2", 60, 5, 3600); got != 5 {
		t.Fatalf("parseClampedInt below min = %d, want 5", got)
	}
	if got := parseClampedInt("9999", 60, 5, 3600); got != 3600 {
		t.Fatalf("parseClampedInt above max = %d, want 3600", got)
	}

	// Headless UI interaction test for two-way slider + direct-typing numeric input.
	enabled := false
	interval := 30
	cooldown := 60
	view := func(c *mui.Context) {
		pal := ResolvePalette(c, ThemeLight)
		mui.Column(c).Fill().Padding(12).Gap(10).Background(pal.Theme.Background).Children(func() {
			sliderInputRow(c, pal, sliderInputSpec{
				Key:        "auto-int",
				Label:      "Clean periodically every",
				Unit:       "min",
				CheckPtr:   &enabled,
				Value:      &interval,
				Min:        1,
				Max:        1440,
				SliderMin:  1,
				SliderMax:  120,
				SliderStep: 1,
			})
			sliderInputRow(c, pal, sliderInputSpec{
				Key:        "auto-cooldown",
				Label:      "Minimum cooldown",
				Unit:       "s",
				Value:      &cooldown,
				Min:        5,
				Max:        3600,
				SliderMin:  5,
				SliderMax:  300,
				SliderStep: 5,
				Disabled:   !enabled,
			})
		})
	}

	tt := mui.NewTester(view, 430, 260)

	// 1. While disabled, checkbox is unchecked and controls are disabled.
	if info, ok := tt.AccessByRole(mui.RoleSlider, "Clean periodically every slider"); !ok || !info.Disabled {
		t.Fatalf("expected disabled interval slider when unchecked; ok=%v info=%+v", ok, info)
	}

	// 2. Enable checkbox -> input & slider become active.
	if err := tt.Click("Clean periodically every"); err != nil {
		t.Fatalf("enable interval checkbox: %v", err)
	}
	if !enabled {
		t.Fatalf("expected enabled=true")
	}

	// 3. Direct typing valid value ABOVE SliderMax (120) but within backend Max (1440):
	//    must preserve exact 360 without truncating to 120.
	if err := tt.Click("Clean periodically every"); err != nil {
		t.Fatalf("toggle back check: %v", err)
	}
	enabled = true
	tt.Frame()
	if info, ok := tt.AccessByRole(mui.RoleTextField, "Clean periodically every"); !ok {
		t.Fatalf("interval text input not found")
	} else {
		tt.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	}
	tt.Key(mui.Cmd, mui.KeyA)
	tt.Type("36a0")
	tt.Key(0, mui.KeyEnter)
	if interval != 360 {
		t.Fatalf("expected interval=360 after typing '36a0' (non-digits stripped, >SliderMax preserved), got %d", interval)
	}
	if info, ok := tt.AccessByRole(mui.RoleTextField, "Clean periodically every"); !ok || info.Value != "360" {
		t.Fatalf("expected input Value=360; ok=%v info=%+v", ok, info)
	}

	// 4. Typing above backend Max (1440) clamps to 1440.
	tt.Key(mui.Cmd, mui.KeyA)
	tt.Type("99999")
	tt.Key(0, mui.KeyEnter)
	if interval != 1440 {
		t.Fatalf("expected interval clamped to 1440, got %d", interval)
	}

	// 5. Typing below Min (5) on cooldown + Enter clamps to 5.
	if info, ok := tt.AccessByRole(mui.RoleTextField, "Minimum cooldown"); !ok {
		t.Fatalf("cooldown text input not found")
	} else {
		tt.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	}
	tt.Key(mui.Cmd, mui.KeyA)
	tt.Type("2")
	tt.Key(0, mui.KeyEnter)
	if cooldown != 5 {
		t.Fatalf("expected cooldown clamped to min 5 on Enter, got %d", cooldown)
	}

	// 6. Dragging / stepping slider syncs bound value & TextInput text.
	if info, ok := tt.AccessByRole(mui.RoleSlider, "Minimum cooldown slider"); !ok {
		t.Fatalf("cooldown slider not found")
	} else {
		// Click near the midpoint of the slider track (5..300, step 5 -> ~150).
		tt.ClickAt(info.Bounds.X+info.Bounds.W*0.5, info.Bounds.Y+info.Bounds.H/2)
	}
	if cooldown <= 5 || cooldown >= 300 || cooldown%5 != 0 {
		t.Fatalf("expected slider click near midpoint to step cooldown in (5,300) multiple of 5, got %d", cooldown)
	}
	if info, ok := tt.AccessByRole(mui.RoleTextField, "Minimum cooldown"); !ok || info.Value != strconv.Itoa(cooldown) {
		t.Fatalf("expected input Value=%d after slider move; ok=%v info=%+v", cooldown, ok, info)
	}
}

func TestP0FakeSwitchesRemovedHotkeyRecorderAndSafeguards(t *testing.T) {
	// 1. Tray init failure must prevent starting hidden even when StartMinimized=true.
	if shouldStartHidden(true, false, true) {
		t.Fatalf("must not start hidden when tray initialization failed")
	}
	if !shouldStartHidden(true, false, false) {
		t.Fatalf("expected StartMinimized=true with healthy tray to start hidden")
	}

	// 2. StartupTaskMismatch option surfaces portable update banner on standard-user MainView.
	svc := NewMockService(false)
	cfg := DefaultSettings()
	cfg.General.Language = LangEnUS
	_ = svc.SaveSettings(context.Background(), cfg)

	app := NewApp(svc, AppOptions{StartupTaskMismatch: true})
	if !app.store.State().StartupMismatchBanner {
		t.Fatalf("expected StartupMismatchBanner=true when StartupTaskMismatch option set for non-admin")
	}
	ttMain := mui.NewTester(app.mainView.View, 430, 435)
	ttMain.SetTitleBar(mui.TitleBar{Height: 36, Right: 92, Bottom: 36})
	if !ttMain.HasText("App updated or moved") {
		t.Fatalf("expected portable update mismatch banner on MainView; texts: %q", ttMain.Texts())
	}

	// 3. Fake switches removed from General & Appearance tabs (no SingleInstance checkbox or Middle click select).
	app.mainView.ShowSettingsPage()
	app.settingsVw.SetActiveTab(0)
	ttMain.Frame()
	if ttMain.HasText("Allow only a single running instance") {
		t.Fatalf("SingleInstance fake switch must not be rendered on General tab")
	}
	app.settingsVw.SetActiveTab(2)
	app.settingsVw.scrolls[2].Y = 600
	ttMain.Frame()
	if ttMain.HasText("Middle click") {
		t.Fatalf("Middle click fake switch must not be rendered on Appearance tab")
	}

	// 4. Hotkey conflict & registered status badges + Click-to-Record + Esc cancel + Clear.
	app.settingsVw.SetActiveTab(1)
	app.settingsVw.scrolls[1].Y = 500
	app.store.Update(func(s *StoreState) {
		s.HotkeyRegistered = false
		s.HotkeyError = "hotkey already registered"
	})
	ttMain.Frame()
	if !ttMain.HasText("Conflict") || !ttMain.HasText("Shortcut registration failed") {
		t.Fatalf("expected hotkey Conflict badge and hint; texts: %q", ttMain.Texts())
	}

	app.store.Update(func(s *StoreState) {
		s.HotkeyRegistered = true
		s.HotkeyError = ""
	})
	ttMain.Frame()
	if !ttMain.HasText("Registered") {
		t.Fatalf("expected hotkey Registered badge; texts: %q", ttMain.Texts())
	}

	// Enter recording mode and press Esc -> cancels recording without exiting Settings page.
	if err := ttMain.Click("Record shortcut"); err != nil {
		t.Fatalf("click Record shortcut: %v", err)
	}
	if !app.settingsVw.IsRecordingHotkey() {
		t.Fatalf("expected recordingHotkey=true after clicking Record shortcut")
	}
	ttMain.Key(0, mui.KeyEscape)
	if app.settingsVw.IsRecordingHotkey() {
		t.Fatalf("expected Esc to cancel hotkey recording")
	}
	if !app.mainView.InSettings() {
		t.Fatalf("Esc during hotkey recording must NOT close Settings page")
	}

	// Record Ctrl+Shift+M.
	if err := ttMain.Click("Record shortcut"); err != nil {
		t.Fatalf("re-click Record shortcut: %v", err)
	}
	ttMain.Key(mui.Ctrl|mui.Shift, mui.KeyM)
	if app.settingsVw.IsRecordingHotkey() {
		t.Fatalf("expected recording mode to end after capturing shortcut")
	}
	gotHK := app.settingsVw.draft.Hotkey
	if !gotHK.Enabled || gotHK.Modifiers != (ModControl|ModShift) || gotHK.VirtualKey != 0x4D {
		t.Fatalf("expected Ctrl+Shift+M recorded, got %+v", gotHK)
	}

	// Clear hotkey -> disabled & shows None.
	if err := ttMain.Click("Clear"); err != nil {
		t.Fatalf("click Clear hotkey: %v", err)
	}
	if app.settingsVw.draft.Hotkey.Enabled || app.settingsVw.draft.Hotkey.VirtualKey != 0 {
		t.Fatalf("expected cleared hotkey, got %+v", app.settingsVw.draft.Hotkey)
	}
	if !ttMain.HasText("None") {
		t.Fatalf("expected None badge after clearing hotkey; texts: %q", ttMain.Texts())
	}
}

func TestBaton2OutcomesWorkingSetRecoveryTopProcsAndLogs(t *testing.T) {
	// 1. P0 #2: Denied and Failed outcomes must NEVER emit a success notification.
	if ShouldNotifyClean(CleanResult{Outcome: OutcomeDenied}) {
		t.Fatalf("denied outcome must not notify")
	}
	if ShouldNotifyClean(CleanResult{Outcome: OutcomeFailed}) {
		t.Fatalf("failed outcome must not notify")
	}
	if title, _, ok := FormatCleanNotification(CleanResult{
		Outcome:       OutcomePartial,
		ReleasedBytes: 128 * 1024 * 1024,
	}, LangEnUS); !ok || !strings.Contains(title, "Partially") {
		t.Fatalf("expected partial notification, got ok=%v title=%q", ok, title)
	}

	// 2. P1 #6: Auto-clean status badges (Paused / DND / PermissionPaused).
	autoOn := AutoCleanConfig{ThresholdEnabled: true, ThresholdPercent: 80, PauseOnFullscreen: true}
	if got := FormatAutoStatusSummary(autoOn, AutoCleanStatus{FullscreenSuppressed: true}, LangEnUS); got != "Auto: DND" {
		t.Fatalf("expected Auto: DND, got %q", got)
	}
	if got := FormatAutoStatusSummary(autoOn, AutoCleanStatus{PermissionPaused: true}, LangEnUS); !strings.Contains(got, "Perm") {
		t.Fatalf("expected permission paused badge, got %q", got)
	}
	if got := FormatAutoStatusSummary(autoOn, AutoCleanStatus{PausedUntil: time.Now().Add(15 * time.Minute)}, LangEnUS); !strings.Contains(got, "Paused") {
		t.Fatalf("expected timed pause badge, got %q", got)
	}

	// 3. P0 #4, P0 #5, P1 #7, P1 #9 inside MainView headless render.
	svc := NewMockService(true)
	cfg := DefaultSettings()
	cfg.General.Language = LangEnUS
	_ = svc.SaveSettings(context.Background(), cfg)

	store := NewStore(cfg)
	snap, _ := svc.GetMemorySnapshot(context.Background())
	procs, _ := svc.TopProcesses(context.Background(), 5)
	store.Update(func(s *StoreState) {
		s.Snapshot = snap
		s.Privilege = svc.GetPrivilegeStatus(context.Background())
		s.RecoveryNotices = []RecoveryNotice{{File: "config.json", BackupPath: "C:\\Data\\config.bak"}}
		s.LastClean = &CleanResult{Outcome: OutcomeDenied, Timestamp: time.Now()}
		s.Logs = []CleanLogEntry{{
			ID:            1,
			Outcome:       OutcomeSucceeded,
			Timestamp:     time.Now(),
			Source:        CleanSourceManual,
			ReleasedBytes: 512 * 1024 * 1024,
			BeforePercent: 80,
			AfterPercent:  65,
			Success:       true,
		}}
	})

	topProcsToggled := false
	recoveryDismissed := false
	sv := NewSettingsView(store, SettingsViewActions{})
	mv := NewMainView(store, sv, MainViewActions{
		OnToggleTopProcs: func(open bool) {
			topProcsToggled = open
			if open {
				store.Update(func(s *StoreState) { s.TopProcesses = procs })
			}
		},
		OnDismissRecovery: func() {
			recoveryDismissed = true
			store.Update(func(s *StoreState) { s.RecoveryDismissed = true })
		},
	})

	tt := mui.NewTester(mv.View, 430, 520)
	tt.SetTitleBar(mui.TitleBar{Height: 36, Right: 92, Bottom: 36})

	// System Working Set shows Current & Peak, denied status bar text, and recovery banner.
	for _, want := range []string{"Current:", "Peak:", "Cleanup denied", "Recovered damaged data file(s)", "Data Folder", "Top Memory Processes (Top 5)"} {
		if !tt.HasText(want) {
			t.Fatalf("MainView missing %q; texts: %q", want, tt.Texts())
		}
	}
	// Collapsed by default -> process names must NOT appear until expanded.
	if tt.HasText("msedge.exe") {
		t.Fatalf("Top 5 drawer must be collapsed by default")
	}

	// Dismiss recovery banner
	if err := tt.Click("Dismiss"); err != nil {
		t.Fatalf("click Dismiss recovery: %v", err)
	}
	if !recoveryDismissed || tt.HasText("Recovered damaged data file(s)") {
		t.Fatalf("expected recovery banner dismissed")
	}

	// Expand Top 5 processes drawer on demand
	if err := tt.Click("Top Memory Processes (Top 5)"); err != nil {
		t.Fatalf("click Top 5 drawer: %v", err)
	}
	if !topProcsToggled || !tt.HasText("msedge.exe") {
		t.Fatalf("expected Top 5 processes visible after expanding; texts: %q", tt.Texts())
	}

	// Open Logs modal and verify summary, Export, and Data Folder controls.
	if err := tt.Click("Log"); err != nil {
		t.Fatalf("click Log: %v", err)
	}
	for _, want := range []string{"1 clean(s) · Total freed 512.0 MB", "Export", "Data Folder"} {
		if !tt.HasText(want) {
			t.Fatalf("Logs modal missing %q; texts: %q", want, tt.Texts())
		}
	}

	// Check PauseOnFullscreen checkbox exists in Settings -> Memory tab.
	mv.LogsOpen = false
	mv.ShowSettingsPage()
	sv.SetActiveTab(1)
	sv.scrolls[1].Y = 380
	tt.Frame()
	if !tt.HasText("Pause auto-clean and notifications during fullscreen") {
		t.Fatalf("expected PauseOnFullscreen checkbox in Memory tab; texts: %q", tt.Texts())
	}
}
