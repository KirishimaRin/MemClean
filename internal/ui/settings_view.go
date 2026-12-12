package ui

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
)

// SettingsViewActions connects embedded SettingsView interactions back to App.
type SettingsViewActions struct {
	OnSave           func(cfg Settings, startupChanged bool) error
	OnReset          func() (Settings, error)
	OnBack           func()
	OnRequestElevate func()
	OnRetryStartup   func()
	OnRebindStartup  func(autoStart bool, skipUAC bool) error
}

// SettingsView renders the embedded 3-tab settings page inside the main window:
// Tab 0: General, Tab 1: Memory, Tab 2: Appearance / Tray.
type SettingsView struct {
	store            *Store
	actions          SettingsViewActions
	activeTab        int
	draft            Settings
	baseline         Settings
	startupDirty     bool
	forceStartupSave bool
	recordingHotkey  bool
	errText          string
	scrolls          [3]mui.ScrollState

	// On-demand live tray preview bitmaps (allocated only while Appearance tab is active).
	previewKey     string
	previewNormalD *mui.Bitmap
	previewWarnD   *mui.Bitmap
	previewDangerD *mui.Bitmap
	previewNormalL *mui.Bitmap
	previewWarnL   *mui.Bitmap
	previewDangerL *mui.Bitmap
}

// NewSettingsView creates an embedded SettingsView initialized from Store.
func NewSettingsView(store *Store, actions SettingsViewActions) *SettingsView {
	initCfg := store.State().Settings
	return &SettingsView{
		store:    store,
		actions:  actions,
		draft:    initCfg,
		baseline: initCfg,
	}
}

// Enter prepares the settings page when navigating from Monitor -> Settings.
// Unsaved edits in draft are preserved; clean drafts refresh from Store.
func (sv *SettingsView) Enter() {
	if !sv.HasUnsavedChanges() {
		latest := sv.store.State().Settings
		sv.draft = latest
		sv.baseline = latest
		sv.startupDirty = false
	}
	sv.recordingHotkey = false
	sv.errText = ""
	for i := range sv.scrolls {
		sv.scrolls[i].Y = 0
	}
}

// ReloadDraft unconditionally resets draft to the latest saved Store settings.
func (sv *SettingsView) ReloadDraft() {
	latest := sv.store.State().Settings
	sv.draft = latest
	sv.baseline = latest
	sv.startupDirty = false
	sv.recordingHotkey = false
	sv.errText = ""
}

// IsRecordingHotkey reports whether the user is actively recording a global shortcut.
func (sv *SettingsView) IsRecordingHotkey() bool {
	return sv.recordingHotkey
}

// SyncStartupFromStore merges asynchronously loaded Windows Task Scheduler
// startup state without clobbering user edits if startup flags were touched.
func (sv *SettingsView) SyncStartupFromStore(opts StartupOptions) {
	sv.baseline.General.LoadOnStartup = opts.AutoStart
	sv.baseline.General.SkipUAC = opts.SkipUAC
	if !sv.startupDirty {
		sv.draft.General.LoadOnStartup = opts.AutoStart
		sv.draft.General.SkipUAC = opts.SkipUAC
	}
}

// HasUnsavedChanges reports whether draft differs from the last saved baseline.
func (sv *SettingsView) HasUnsavedChanges() bool {
	return sv.draft != sv.baseline
}

// SetActiveTab selects a settings tab programmatically (0=General, 1=Memory, 2=Appearance).
func (sv *SettingsView) SetActiveTab(idx int) {
	if idx >= 0 && idx <= 2 {
		if sv.activeTab == 2 && idx != 2 {
			sv.ReleasePreviewBitmaps()
		}
		if sv.activeTab != idx {
			sv.recordingHotkey = false
		}
		sv.activeTab = idx
	}
}

// ReleasePreviewBitmaps drops cached preview bitmaps when leaving the Appearance
// tab or hiding/closing the main window so memory stays minimal in tray mode.
func (sv *SettingsView) ReleasePreviewBitmaps() {
	sv.previewKey = ""
	sv.previewNormalD = nil
	sv.previewWarnD = nil
	sv.previewDangerD = nil
	sv.previewNormalL = nil
	sv.previewWarnL = nil
	sv.previewDangerL = nil
}

// RenderEmbedded builds the settings tabs, strictly clipped scroll body, and
// fixed 3-button footer inside the shared main window column.
func (sv *SettingsView) RenderEmbedded(c *mui.Context, st StoreState, pal Palette, tr Strings) {
	t := pal.Theme

	// Fixed non-shrinking top tab header with opaque background + external gap
	// so scrolled cards never overlap or clip into the tab strip.
	mui.Column(c.Key("settings-header")).
		Shrink(0).
		Background(t.Background).
		Children(func() {
			mui.Row(c).Padding(0, 14, 0, 14).Children(func() {
				if mui.Tabs(c.Key("settings-tabs"), &sv.activeTab, tr.TabGeneral, tr.TabMemory, tr.TabAppearance).Changed() {
					if sv.activeTab != 2 {
						sv.ReleasePreviewBitmaps()
					}
				}
			})
			mui.Divider(c)
			// 6 DIP breathing gap strictly outside the scroll viewport.
			mui.Box(c).Height(6).Shrink(0).Background(t.Background)
		})

	// Per-tab independent scroll viewport with strict MinHeight(0)+Shrink(1)+Clip().
	tabKey := fmt.Sprintf("settings-scroll-tab-%d", sv.activeTab)
	mui.Scroll(c.Key(tabKey)).
		Grow(1).
		Shrink(1).
		MinHeight(0).
		Clip().
		TrackScroll(&sv.scrolls[sv.activeTab]).
		Padding(2, 14, 12, 14).
		Gap(10).
		Children(func() {
			switch sv.activeTab {
			case 0:
				sv.renderGeneralTab(c, st, pal, tr)
			case 1:
				sv.renderMemoryTab(c, st, pal, tr)
			case 2:
				sv.renderAppearanceTab(c, pal, tr)
			}
		})

	// Validation error bar (non-shrinking, outside scroll viewport).
	if sv.errText != "" {
		mui.Row(c.Key("settings-err")).
			Shrink(0).
			Padding(6, 14).
			Background(pal.BannerBg).
			BorderWidth(1, 0, 0, 0).
			BorderColor(pal.BannerBorder).
			Children(func() {
				mui.Text(c, sv.errText).FontSize(11.5).TextColor(pal.BannerText)
			})
	}

	// Fixed non-shrinking 3-button footer: Reset / Cancel / Save.
	mui.Column(c.Key("settings-footer")).
		Shrink(0).
		Background(pal.StatusBarBg).
		Children(func() {
			mui.Divider(c)
			mui.Row(c).Padding(8, 14).Gap(8).AlignItems(mui.Center).Children(func() {
				if mui.Button(c.Key("settings-reset"), tr.BtnResetDefaults).Clicked() {
					if sv.actions.OnReset != nil {
						if resetCfg, err := sv.actions.OnReset(); err != nil {
							sv.errText = err.Error()
						} else {
							sv.draft = resetCfg
							sv.baseline = resetCfg
							sv.startupDirty = false
							sv.errText = ""
							c.Toast(tr.SavedToast)
						}
					} else {
						def := DefaultSettings()
						sv.draft = def
						sv.baseline = def
						sv.startupDirty = false
						sv.errText = ""
					}
				}

				mui.Spacer(c)

				if mui.Button(c.Key("settings-cancel"), tr.BtnCancel).Clicked() {
					sv.ReloadDraft()
					sv.ReleasePreviewBitmaps()
					if sv.actions.OnBack != nil {
						sv.actions.OnBack()
					}
				}

				if mui.PrimaryButton(c.Key("settings-save"), tr.BtnSave).Clicked() {
					sv.recordingHotkey = false
					if sv.saveDraft(c, tr) {
						sv.ReleasePreviewBitmaps()
						if sv.actions.OnBack != nil {
							sv.actions.OnBack()
						}
					}
				}
			})
		})
}

// View provides a standalone wrapper for headless unit tests of SettingsView.
func (sv *SettingsView) View(c *mui.Context) {
	st := sv.store.State()
	tr := StringsFor(sv.draft.General.Language)
	pal := ResolvePalette(c, sv.draft.General.Theme)
	t := pal.Theme

	if !sv.recordingHotkey && c.Shortcut(0, mui.KeyEscape) && sv.actions.OnBack != nil {
		sv.actions.OnBack()
	}

	mui.Column(c).Fill().Background(t.Background).Children(func() {
		sv.RenderEmbedded(c, st, pal, tr)
	})
}

func (sv *SettingsView) saveDraft(c *mui.Context, tr Strings) bool {
	if err := sv.draft.Validate(); err != nil {
		sv.errText = err.Error()
		return false
	}
	st := sv.store.State()
	startupChanged := sv.forceStartupSave ||
		(sv.startupDirty &&
			(sv.draft.General.LoadOnStartup != sv.baseline.General.LoadOnStartup ||
				sv.draft.General.SkipUAC != sv.baseline.General.SkipUAC))
	if sv.actions.OnSave != nil {
		if err := sv.actions.OnSave(sv.draft, startupChanged); err != nil {
			switch {
			case errors.Is(err, ErrStartupHintWrite):
				sv.forceStartupSave = true
				sv.errText = tr.StartupHintWriteErr
			case errors.Is(err, ErrTaskMismatch):
				if st.Privilege.IsAdmin {
					sv.errText = tr.StartupTaskMismatchAdmin
				} else {
					sv.errText = tr.StartupTaskMismatchUser
				}
			default:
				sv.errText = FormatUserError(err.Error(), sv.draft.General.Language)
			}
			return false
		}
	}
	sv.baseline = sv.draft
	sv.startupDirty = false
	sv.forceStartupSave = false
	sv.errText = ""
	c.Toast(tr.SavedToast)
	return true
}

func (sv *SettingsView) renderGeneralTab(c *mui.Context, st StoreState, pal Palette, tr Strings) {
	t := pal.Theme
	startupUnavailable := st.StartupLoadState == StartupLoadLoading || st.StartupLoadState == StartupLoadError

	// Startup & Elevation card (with async 3-state indicator & portable Skip-UAC note).
	settingsSection(c, "sec-startup", tr.SectionStartup, pal, func() {
		if mui.Checkbox(c.Key("opt-startup"), &sv.draft.General.LoadOnStartup, tr.OptLoadOnStartup).
			Disabled(startupUnavailable).Changed() {
			sv.startupDirty = true
		}
		if mui.Checkbox(c.Key("opt-skip-uac"), &sv.draft.General.SkipUAC, tr.OptSkipUAC).
			Disabled(startupUnavailable).Changed() {
			sv.startupDirty = true
		}
		mui.Text(c, tr.OptSkipUACNote).FontSize(11).TextColor(t.TextMuted).Margin(0, 0, 0, 22)

		switch st.StartupLoadState {
		case StartupLoadLoading:
			mui.Text(c, tr.StartupLoading).FontSize(11).TextColor(t.TextMuted).Margin(0, 0, 0, 22)
		case StartupLoadError:
			if st.StartupTaskMismatch {
				msg := tr.StartupTaskMismatchUser
				if st.Privilege.IsAdmin {
					msg = tr.StartupTaskMismatchAdmin
				}
				mui.Column(c.Key("startup-mismatch-box")).Gap(6).Margin(2, 0, 0, 22).Children(func() {
					mui.Text(c, msg).FontSize(11).TextColor(pal.WarningColor)
					mui.Row(c.Key("startup-mismatch-actions")).Gap(6).AlignItems(mui.Center).Children(func() {
						if st.Privilege.IsAdmin && sv.actions.OnRebindStartup != nil {
							if mui.Button(c.Key("btn-rebind-task"), tr.BtnRebindTask).Clicked() {
								if err := sv.actions.OnRebindStartup(sv.draft.General.LoadOnStartup, true); err != nil {
									sv.errText = FormatUserError(err.Error(), sv.draft.General.Language)
								} else {
									sv.draft.General.SkipUAC = true
									sv.baseline.General.LoadOnStartup = sv.draft.General.LoadOnStartup
									sv.baseline.General.SkipUAC = true
									sv.startupDirty = false
									sv.forceStartupSave = false
									sv.errText = ""
									c.Toast(tr.SavedToast)
								}
							}
							if mui.Button(c.Key("btn-remove-old-task"), tr.BtnRemoveOldTask).Clicked() {
								if err := sv.actions.OnRebindStartup(false, false); err != nil {
									sv.errText = FormatUserError(err.Error(), sv.draft.General.Language)
								} else {
									sv.draft.General.LoadOnStartup = false
									sv.draft.General.SkipUAC = false
									sv.baseline.General.LoadOnStartup = false
									sv.baseline.General.SkipUAC = false
									sv.startupDirty = false
									sv.forceStartupSave = false
									sv.errText = ""
									c.Toast(tr.SavedToast)
								}
							}
						}
						if mui.Button(c.Key("btn-retry-startup"), tr.BtnRetry).Clicked() {
							if sv.actions.OnRetryStartup != nil {
								sv.actions.OnRetryStartup()
							}
						}
					})
				})
			} else {
				mui.Row(c.Key("startup-err-row")).Gap(6).AlignItems(mui.Center).Margin(0, 0, 0, 22).Children(func() {
					mui.Text(c, tr.StartupLoadFailed).FontSize(11).TextColor(pal.WarningColor).Grow(1)
					if mui.Button(c.Key("btn-retry-startup"), tr.BtnRetry).Clicked() {
						if sv.actions.OnRetryStartup != nil {
							sv.actions.OnRetryStartup()
						}
					}
				})
			}
		}
	})

	// Window & Interface card
	settingsSection(c, "sec-window", tr.SectionWindow, pal, func() {
		mui.Checkbox(c.Key("opt-start-min"), &sv.draft.General.StartMinimized, tr.OptStartMinimized)
		mui.Checkbox(c.Key("opt-close-tray"), &sv.draft.General.CloseToTray, tr.OptCloseToTray)
		mui.Checkbox(c.Key("opt-tray-free-gpu"), &sv.draft.General.TrayFreeGPUOnHide, tr.OptTrayFreeGPU)
		mui.Checkbox(c.Key("opt-always-top"), &sv.draft.General.AlwaysOnTop, tr.OptAlwaysOnTop)

		mui.Divider(c)

		themeOpts := []string{tr.MenuThemeSystem, tr.MenuThemeLight, tr.MenuThemeDark}
		themeCur := themeLabel(sv.draft.General.Theme, tr)
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Text(c, tr.OptTheme).Grow(1).FontSize(12.5)
			if mui.Select(c.Key("opt-theme"), &themeCur, themeOpts).Width(150).Label(tr.OptTheme).Changed() {
				sv.draft.General.Theme = themeFromLabel(themeCur, tr)
			}
		})

		langOpts := []string{"简体中文", "English"}
		langCur := "English"
		if sv.draft.General.Language == LangZhCN {
			langCur = "简体中文"
		}
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Text(c, tr.OptLanguage).Grow(1).FontSize(12.5)
			if mui.Select(c.Key("opt-lang"), &langCur, langOpts).Width(150).Label(tr.OptLanguage).Changed() {
				if langCur == "简体中文" {
					sv.draft.General.Language = LangZhCN
				} else {
					sv.draft.General.Language = LangEnUS
				}
			}
		})
	})

	// Privilege Status & Elevation card
	settingsSection(c, "sec-priv", tr.SectionPrivilege, pal, func() {
		mui.Column(c).Gap(6).Children(func() {
			mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
				if st.Privilege.IsAdmin {
					mui.Badge(c, tr.BadgeAdmin).Background(pal.BadgeAdminBg).TextColor(pal.BadgeAdminText)
				} else {
					mui.Badge(c, tr.BadgeStandard).Background(pal.BadgeUserBg).TextColor(pal.BadgeUserText)
					mui.Spacer(c)
					if mui.PrimaryButton(c.Key("btn-elevate-settings"), tr.BtnElevateNow).Clicked() {
						if sv.actions.OnRequestElevate != nil {
							sv.actions.OnRequestElevate()
						}
					}
				}
			})
			detail := tr.PrivStandardDetail
			if st.Privilege.IsAdmin {
				detail = tr.PrivAdminDetail
			}
			mui.Text(c, detail).FontSize(11.5).TextColor(t.TextMuted)
		})
	})
}

func (sv *SettingsView) renderMemoryTab(c *mui.Context, st StoreState, pal Palette, tr Strings) {
	t := pal.Theme

	// 8 memory regions checkboxes
	settingsSection(c, "sec-regions", tr.SectionRegions, pal, func() {
		mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
			mui.Badge(c, fmt.Sprintf("%d / %d", sv.draft.Regions.Count(), len(AllRegions)))
			mui.Spacer(c)
			if mui.Button(c.Key("btn-reg-rec"), tr.BtnSelectRecommended).Clicked() {
				sv.draft.Regions = RegionRecommended
			}
			if mui.Button(c.Key("btn-reg-all"), tr.BtnSelectAll).Clicked() {
				sv.draft.Regions = RegionAll
			}
		})

		for _, r := range AllRegions {
			checked := sv.draft.Regions.Has(r.Mask)
			if mui.Checkbox(c.Key("reg-"+r.ID), &checked, tr.RegionNames[r.Mask]).Changed() {
				if checked {
					sv.draft.Regions |= r.Mask
				} else {
					sv.draft.Regions &^= r.Mask
				}
			}
			if note := tr.RegionNotes[r.Mask]; note != "" {
				mui.Text(c, note).FontSize(11).TextColor(t.TextMuted).Margin(0, 0, 2, 22)
			}
		}
	})

	// Automatic cleaning triggers (slider + direct-typing numeric input)
	settingsSection(c, "sec-auto", tr.SectionAutoClean, pal, func() {
		sliderInputRow(c, pal, sliderInputSpec{
			Key:        "auto-thresh",
			Label:      tr.OptAutoThreshold,
			Unit:       tr.UnitPercent,
			CheckPtr:   &sv.draft.Auto.ThresholdEnabled,
			Value:      &sv.draft.Auto.ThresholdPercent,
			Min:        1,
			Max:        100,
			SliderMin:  1,
			SliderMax:  100,
			SliderStep: 1,
		})

		mui.Divider(c)

		sliderInputRow(c, pal, sliderInputSpec{
			Key:        "auto-int",
			Label:      tr.OptAutoInterval,
			Unit:       tr.UnitMinutes,
			CheckPtr:   &sv.draft.Auto.IntervalEnabled,
			Value:      &sv.draft.Auto.IntervalMinutes,
			Min:        1,
			Max:        1440,
			SliderMin:  1,
			SliderMax:  120,
			SliderStep: 1,
		})

		mui.Divider(c)

		autoAny := sv.draft.Auto.ThresholdEnabled || sv.draft.Auto.IntervalEnabled
		sliderInputRow(c, pal, sliderInputSpec{
			Key:        "auto-cooldown",
			Label:      tr.OptCooldownSec,
			Unit:       tr.UnitSeconds,
			Value:      &sv.draft.Auto.CooldownSeconds,
			Min:        5,
			Max:        3600,
			SliderMin:  5,
			SliderMax:  300,
			SliderStep: 5,
			Disabled:   !autoAny,
		})

		mui.Divider(c)
		mui.Checkbox(c.Key("auto-fullscreen"), &sv.draft.Auto.PauseOnFullscreen, tr.OptPauseOnFullscreen)
	})

	// Global hotkey recorder, live registration status badge, & confirmation
	settingsSection(c, "sec-hotkey", tr.SectionHotkey, pal, func() {
		if sv.recordingHotkey {
			if c.Shortcut(0, mui.KeyEscape) {
				sv.recordingHotkey = false
			} else if mods, vk, ok := captureHotkeyShortcut(c); ok {
				sv.draft.Hotkey = HotkeyConfig{
					Enabled:    true,
					Modifiers:  mods,
					VirtualKey: vk,
				}
				sv.recordingHotkey = false
			}
		}

		mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
			if mui.Checkbox(c.Key("hk-en"), &sv.draft.Hotkey.Enabled, tr.OptEnableHotkey).Grow(1).Changed() {
				if sv.draft.Hotkey.Enabled && (sv.draft.Hotkey.Modifiers == 0 || sv.draft.Hotkey.VirtualKey == 0) {
					sv.draft.Hotkey.Modifiers = ModControl
					sv.draft.Hotkey.VirtualKey = 0x70 // F1
				}
				if !sv.draft.Hotkey.Enabled {
					sv.recordingHotkey = false
				}
			}
			if acc := FormatHotkeyAccelerator(sv.draft.Hotkey); acc != "" {
				mui.Badge(c, acc).Background(t.Accent).TextColor(t.AccentText)
			} else {
				mui.Badge(c, tr.HotkeyUnset).Background(t.SurfaceHover).TextColor(t.TextMuted)
			}

			// Live global hotkey registration status badge (reflects saved active hotkey)
			savedAcc := FormatHotkeyAccelerator(st.Settings.Hotkey)
			draftAcc := FormatHotkeyAccelerator(sv.draft.Hotkey)
			if st.Settings.Hotkey.Enabled && savedAcc != "" && savedAcc == draftAcc {
				if st.HotkeyRegistered {
					mui.Badge(c, tr.HotkeyStatusRegistered).
						Background(pal.BadgeAdminBg).
						TextColor(pal.BadgeAdminText)
				} else if st.HotkeyError != "" {
					mui.Badge(c, tr.HotkeyStatusConflict).
						Background(pal.BadgeUserBg).
						TextColor(pal.BadgeUserText)
				}
			}
		})

		// Click-to-record + Clear controls
		mui.Row(c.Key("hk-rec-row")).Gap(6).AlignItems(mui.Center).Children(func() {
			if sv.recordingHotkey {
				if mui.PrimaryButton(c.Key("hk-record"), tr.BtnRecordingHotkey).Grow(1).Clicked() {
					sv.recordingHotkey = false
				}
			} else {
				if mui.Button(c.Key("hk-record"), tr.BtnRecordHotkey).Grow(1).Clicked() {
					sv.recordingHotkey = true
				}
			}
			hasHotkey := sv.draft.Hotkey.Enabled || sv.draft.Hotkey.Modifiers != 0 || sv.draft.Hotkey.VirtualKey != 0
			if mui.Button(c.Key("hk-clear"), tr.BtnClearHotkey).Disabled(!hasHotkey).Clicked() {
				sv.draft.Hotkey = HotkeyConfig{}
				sv.recordingHotkey = false
			}
		})

		if st.HotkeyError != "" && sv.draft.Hotkey.Enabled &&
			FormatHotkeyAccelerator(st.Settings.Hotkey) == FormatHotkeyAccelerator(sv.draft.Hotkey) {
			mui.Text(c, tr.HotkeyConflictHint).FontSize(11).TextColor(pal.WarningColor)
		}

		mui.Divider(c)
		mui.Checkbox(c.Key("opt-confirm"), &sv.draft.ConfirmClean, tr.OptConfirmBefore)
	})
}

func (sv *SettingsView) renderAppearanceTab(c *mui.Context, pal Palette, tr Strings) {
	t := pal.Theme

	// On-demand live tray preview card
	sv.ensurePreviewBitmaps()
	settingsSection(c, "sec-preview", tr.SectionTrayPreview, pal, func() {
		mui.Row(c).Gap(10).Children(func() {
			renderPreviewStrip(c, tr.PreviewDarkBar, mui.Hex("#181A20"), mui.Hex("#CBD5E1"),
				sv.previewNormalD, sv.previewWarnD, sv.previewDangerD)
			renderPreviewStrip(c, tr.PreviewLightBar, mui.Hex("#E5E9F0"), mui.Hex("#334155"),
				sv.previewNormalL, sv.previewWarnL, sv.previewDangerL)
		})
	})

	// Thresholds card (slider + direct-typing numeric input)
	settingsSection(c, "sec-thresh", tr.SectionThresholds, pal, func() {
		sliderInputRow(c, pal, sliderInputSpec{
			Key:        "warn-pct",
			Label:      tr.OptWarningPercent,
			Unit:       tr.UnitPercent,
			Value:      &sv.draft.WarningPercent,
			Min:        1,
			Max:        99,
			SliderMin:  1,
			SliderMax:  99,
			SliderStep: 1,
		})
		sliderInputRow(c, pal, sliderInputSpec{
			Key:        "danger-pct",
			Label:      tr.OptDangerPercent,
			Unit:       tr.UnitPercent,
			Value:      &sv.draft.DangerPercent,
			Min:        2,
			Max:        100,
			SliderMin:  2,
			SliderMax:  100,
			SliderStep: 1,
		})
	})

	// Colors card: tidy 2-column grid for all 5 ColorWells
	settingsSection(c, "sec-colors", tr.SectionColors, pal, func() {
		mui.Checkbox(c.Key("tray-use-colors"), &sv.draft.Tray.UseColors, tr.OptUseTrayColors)
		mui.Column(c).Gap(8).Children(func() {
			mui.Row(c).Gap(12).Children(func() {
				colorCell(c, "col-text", tr.OptTextColor, &sv.draft.Tray.TextColor, mui.Hex("#FFFFFF"), t)
				colorCell(c, "col-bg", tr.OptBgColor, &sv.draft.Tray.BackgroundColor, mui.Hex("#1F2937"), t)
			})
			mui.Row(c).Gap(12).Children(func() {
				colorCell(c, "col-norm", tr.OptNormalColor, &sv.draft.Tray.NormalColor, mui.Hex("#2F855A"), t)
				colorCell(c, "col-warn", tr.OptWarningColor, &sv.draft.Tray.WarningColor, mui.Hex("#D97706"), t)
			})
			mui.Row(c).Gap(12).Children(func() {
				colorCell(c, "col-dang", tr.OptDangerColor, &sv.draft.Tray.DangerColor, mui.Hex("#DC2626"), t)
				mui.Box(c).Grow(1)
			})
		})
	})

	// Tray icon visual style
	settingsSection(c, "sec-tray-style", tr.SectionTrayStyle, pal, func() {
		mui.Row(c).Gap(12).Wrap().Children(func() {
			mui.Checkbox(c.Key("tray-trans"), &sv.draft.Tray.TransparentBg, tr.OptTransparentBg)
			mui.Checkbox(c.Key("tray-round"), &sv.draft.Tray.RoundedCorners, tr.OptRoundedCorners)
			mui.Checkbox(c.Key("tray-border"), &sv.draft.Tray.ShowBorder, tr.OptShowBorder)
		})

		sliderInputRow(c, pal, sliderInputSpec{
			Key:        "tray-radius",
			Label:      tr.OptCornerRadius,
			Unit:       tr.UnitPixels,
			Value:      &sv.draft.Tray.CornerRadius,
			Min:        0,
			Max:        14,
			SliderMin:  0,
			SliderMax:  14,
			SliderStep: 1,
			Disabled:   !sv.draft.Tray.RoundedCorners,
		})

		fontOpts := []string{
			tr.FontStyleLabels[TrayFontBoldSans],
			tr.FontStyleLabels[TrayFontCompactMono],
			tr.FontStyleLabels[TrayFontClassic],
		}
		fontCur := tr.FontStyleLabels[sv.draft.Tray.FontStyle]
		if fontCur == "" {
			fontCur = fontOpts[0]
		}
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Text(c, tr.OptFontStyle).Grow(1).FontSize(12.5)
			if mui.Select(c.Key("tray-font"), &fontCur, fontOpts).Width(175).Label(tr.OptFontStyle).Changed() {
				sv.draft.Tray.FontStyle = fontStyleFromLabel(fontCur, tr)
			}
		})
	})

	// Refresh interval, notifications & tray click actions
	settingsSection(c, "sec-behavior", tr.SectionBehavior, pal, func() {
		sliderInputRow(c, pal, sliderInputSpec{
			Key:        "refresh-ms",
			Label:      tr.OptRefreshMs,
			Unit:       tr.UnitMillis,
			Value:      &sv.draft.Tray.RefreshIntervalMs,
			Min:        250,
			Max:        10000,
			SliderMin:  250,
			SliderMax:  5000,
			SliderStep: 250,
		})

		mui.Checkbox(c.Key("opt-notif"), &sv.draft.Notifications, tr.OptShowNotif)

		mui.Divider(c)
		actionSelectRow(c, "act-left", tr.OptLeftClick, &sv.draft.Tray.LeftClickAction, tr)
		actionSelectRow(c, "act-dbl", tr.OptDoubleClick, &sv.draft.Tray.DoubleClickAction, tr)
	})
}

func (sv *SettingsView) ensurePreviewBitmaps() {
	sample := TrayRenderInput{
		Percent:        42,
		WarningPercent: sv.draft.WarningPercent,
		DangerPercent:  sv.draft.DangerPercent,
		Style:          sv.draft.Tray,
		Size:           64,
	}
	key := trayCacheKey(sample)
	if key == sv.previewKey && sv.previewNormalD != nil {
		return
	}
	mk := func(pct int, dark bool) *mui.Bitmap {
		in := sample
		in.Percent = pct
		in.TaskbarDark = dark
		return mui.NewBitmap(RenderTrayIconImage(in))
	}
	warnSample := sv.draft.WarningPercent + 2
	if warnSample >= sv.draft.DangerPercent {
		warnSample = sv.draft.WarningPercent
	}
	dangerSample := sv.draft.DangerPercent + 3
	if dangerSample > 100 {
		dangerSample = 98
	}
	sv.previewNormalD = mk(42, true)
	sv.previewWarnD = mk(warnSample, true)
	sv.previewDangerD = mk(dangerSample, true)
	sv.previewNormalL = mk(42, false)
	sv.previewWarnL = mk(warnSample, false)
	sv.previewDangerL = mk(dangerSample, false)
	sv.previewKey = key
}

func renderPreviewStrip(c *mui.Context, label string, bg, textColor mui.Color, n, w, d *mui.Bitmap) {
	mui.Column(c).Grow(1).Padding(8, 10).Gap(6).Radius(7).Background(bg).Children(func() {
		mui.Text(c, label).FontSize(11).TextColor(textColor)
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			if n != nil {
				mui.Image(c, n).Size(26, 26)
			}
			if w != nil {
				mui.Image(c, w).Size(26, 26)
			}
			if d != nil {
				mui.Image(c, d).Size(26, 26)
			}
		})
	})
}

func settingsSection(c *mui.Context, key, title string, pal Palette, body func()) {
	t := pal.Theme
	mui.Column(c.Key(key)).
		Padding(10, 12).
		Gap(8).
		Radius(8).
		Background(pal.CardBg).
		Border(1, pal.CardBorder).
		Children(func() {
			mui.Text(c, title).FontSize(12.5).Bold().TextColor(t.Text)
			body()
		})
}

func colorCell(c *mui.Context, key, label string, hexPtr *string, fallback mui.Color, t *mui.Theme) {
	col := HexToUIColor(*hexPtr, fallback)
	mui.Row(c.Key(key)).Grow(1).Gap(8).AlignItems(mui.Center).Children(func() {
		if mui.ColorWell(c.Key(key+"-well"), &col).Label(label).Changed() {
			*hexPtr = ColorToHex(col)
		}
		mui.Column(c).Gap(1).Children(func() {
			mui.Text(c, label).FontSize(11.5)
			mui.Text(c, *hexPtr).FontSize(10.5).Font("monospace").TextColor(t.TextMuted)
		})
	})
}

func actionSelectRow(c *mui.Context, key, label string, target *TrayAction, tr Strings) {
	opts := []string{
		tr.TrayActionLabels[TrayActionToggleMain],
		tr.TrayActionLabels[TrayActionCleanNow],
		tr.TrayActionLabels[TrayActionSettings],
		tr.TrayActionLabels[TrayActionLogs],
		tr.TrayActionLabels[TrayActionNone],
	}
	cur := tr.TrayActionLabels[*target]
	if cur == "" {
		cur = opts[0]
	}
	mui.Row(c.Key(key)).Gap(8).AlignItems(mui.Center).Children(func() {
		mui.Text(c, label).Grow(1).FontSize(12.5)
		if mui.Select(c.Key(key+"-sel"), &cur, opts).Width(160).Label(label).Changed() {
			*target = trayActionFromLabel(cur, tr)
		}
	})
}

func themeLabel(m ThemeMode, tr Strings) string {
	switch m {
	case ThemeLight:
		return tr.MenuThemeLight
	case ThemeDark:
		return tr.MenuThemeDark
	default:
		return tr.MenuThemeSystem
	}
}

func themeFromLabel(label string, tr Strings) ThemeMode {
	switch label {
	case tr.MenuThemeLight:
		return ThemeLight
	case tr.MenuThemeDark:
		return ThemeDark
	default:
		return ThemeSystem
	}
}

func fontStyleFromLabel(label string, tr Strings) TrayFontStyle {
	for k, v := range tr.FontStyleLabels {
		if v == label {
			return k
		}
	}
	return TrayFontBoldSans
}

func trayActionFromLabel(label string, tr Strings) TrayAction {
	for k, v := range tr.TrayActionLabels {
		if v == label {
			return k
		}
	}
	return TrayActionNone
}

type sliderInputSpec struct {
	Key        string
	Label      string
	Unit       string
	CheckPtr   *bool
	Value      *int
	Min        int
	Max        int
	SliderMin  int
	SliderMax  int
	SliderStep float64
	Disabled   bool
}

type sliderInputState struct {
	text       string
	lastSynced int
	editing    bool
}

// sliderInputRow renders a compact two-row control tuned for the 430 DIP settings page:
//   Row 1: optional checkbox + label on the left, right-aligned direct-typing numeric TextInput + unit on the right.
//   Row 2: full-width Slider synchronized bidirectionally with the numeric input.
// When *spec.Value exceeds SliderMax (valid for wide backend limits like 1440 min or 3600 s),
// the slider thumb rests at SliderMax without truncating the user's exact typed value.
func sliderInputRow(c *mui.Context, pal Palette, spec sliderInputSpec) {
	t := pal.Theme
	disabled := spec.Disabled || (spec.CheckPtr != nil && !*spec.CheckPtr)

	if spec.SliderMin < spec.Min {
		spec.SliderMin = spec.Min
	}
	if spec.SliderMax <= spec.SliderMin || spec.SliderMax > spec.Max {
		spec.SliderMax = spec.Max
	}
	if spec.SliderStep <= 0 {
		spec.SliderStep = 1
	}

	col := mui.Column(c.Key(spec.Key)).Gap(4)
	st := mui.Local(col, "state", func() sliderInputState {
		return sliderInputState{
			text:       strconv.Itoa(*spec.Value),
			lastSynced: *spec.Value,
		}
	})

	// Resync text box when *spec.Value changed externally (Reset / ReloadDraft / slider drag).
	if !st.editing && st.lastSynced != *spec.Value {
		st.text = strconv.Itoa(*spec.Value)
		st.lastSynced = *spec.Value
	}

	inputW := float32(62)
	if spec.Max >= 10000 {
		inputW = 72
	}

	col.Children(func() {
		// Row 1: Checkbox/Label + direct-typing numeric input + unit
		mui.Row(c.Key(spec.Key+"-top")).Gap(8).AlignItems(mui.Center).Children(func() {
			if spec.CheckPtr != nil {
				mui.Checkbox(c.Key(spec.Key+"-en"), spec.CheckPtr, spec.Label).Grow(1)
			} else {
				lbl := mui.Text(c, spec.Label).Grow(1).FontSize(12.5)
				if disabled {
					lbl.TextColor(t.TextMuted)
				}
			}

			mui.Row(c.Key(spec.Key+"-val-box")).Gap(4).AlignItems(mui.Center).Shrink(0).Children(func() {
				inp := mui.TextInput(c.Key(spec.Key+"-input"), &st.text).
					Width(inputW).
					Disabled(disabled).
					Label(spec.Label).
					TextAlign(mui.End).
					FontFeatures("tnum")

				if inp.Changed() {
					digits := sanitizeDigits(st.text)
					st.text = digits
					if digits != "" {
						if n, err := strconv.Atoi(digits); err == nil {
							if n > spec.Max {
								*spec.Value = spec.Max
								st.text = strconv.Itoa(spec.Max)
								st.lastSynced = spec.Max
							} else if n >= spec.Min {
								*spec.Value = n
								st.lastSynced = n
							}
						}
					}
				}

				focused := inp.Focused()
				if inp.Submitted() || (st.editing && !focused) {
					committed := parseClampedInt(st.text, *spec.Value, spec.Min, spec.Max)
					*spec.Value = committed
					st.text = strconv.Itoa(committed)
					st.lastSynced = committed
				}
				st.editing = focused

				if spec.Unit != "" {
					mui.Text(c, spec.Unit).FontSize(11.5).TextColor(t.TextMuted).MinWidth(24)
				}
			})
		})

		// Row 2: Full-width synchronized slider
		sliderVal := float64(clampInt(*spec.Value, spec.SliderMin, spec.SliderMax))
		slRow := mui.Row(c.Key(spec.Key + "-sl-row")).AlignItems(mui.Center)
		if spec.CheckPtr != nil {
			slRow.Margin(0, 0, 0, 22)
		}
		slRow.Children(func() {
			if mui.Slider(c.Key(spec.Key+"-slider"), &sliderVal, float64(spec.SliderMin), float64(spec.SliderMax)).
				Step(spec.SliderStep).
				Disabled(disabled).
				Label(spec.Label + " slider").
				Grow(1).
				Changed() {
				next := clampInt(int(math.Round(sliderVal)), spec.Min, spec.Max)
				*spec.Value = next
				st.text = strconv.Itoa(next)
				st.lastSynced = next
				st.editing = false
			}
		})
	})
}

func sanitizeDigits(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func parseClampedInt(raw string, fallback, lo, hi int) int {
	digits := sanitizeDigits(raw)
	if digits == "" {
		return clampInt(fallback, lo, hi)
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return clampInt(fallback, lo, hi)
	}
	return clampInt(n, lo, hi)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type recordableKey struct {
	uiKey mui.Key
	vk    uint32
}

var recordableHotkeyKeys = []recordableKey{
	{mui.KeyF1, 0x70}, {mui.KeyF2, 0x71}, {mui.KeyF3, 0x72}, {mui.KeyF4, 0x73},
	{mui.KeyF5, 0x74}, {mui.KeyF6, 0x75}, {mui.KeyF7, 0x76}, {mui.KeyF8, 0x77},
	{mui.KeyF9, 0x78}, {mui.KeyF10, 0x79}, {mui.KeyF11, 0x7A}, {mui.KeyF12, 0x7B},
	{mui.KeyA, 0x41}, {mui.KeyB, 0x42}, {mui.KeyC, 0x43}, {mui.KeyD, 0x44},
	{mui.KeyE, 0x45}, {mui.KeyF, 0x46}, {mui.KeyG, 0x47}, {mui.KeyH, 0x48},
	{mui.KeyI, 0x49}, {mui.KeyJ, 0x4A}, {mui.KeyK, 0x4B}, {mui.KeyL, 0x4C},
	{mui.KeyM, 0x4D}, {mui.KeyN, 0x4E}, {mui.KeyO, 0x4F}, {mui.KeyP, 0x50},
	{mui.KeyQ, 0x51}, {mui.KeyR, 0x52}, {mui.KeyS, 0x53}, {mui.KeyT, 0x54},
	{mui.KeyU, 0x55}, {mui.KeyV, 0x56}, {mui.KeyW, 0x57}, {mui.KeyX, 0x58},
	{mui.KeyY, 0x59}, {mui.KeyZ, 0x5A},
	{mui.Key0, 0x30}, {mui.Key1, 0x31}, {mui.Key2, 0x32}, {mui.Key3, 0x33},
	{mui.Key4, 0x34}, {mui.Key5, 0x35}, {mui.Key6, 0x36}, {mui.Key7, 0x37},
	{mui.Key8, 0x38}, {mui.Key9, 0x39},
}

// captureHotkeyShortcut captures any non-empty modifier + supported key press
// while hotkey recording mode is active.
func captureHotkeyShortcut(c *mui.Context) (uint32, uint32, bool) {
	for mask := uint32(1); mask <= 15; mask++ {
		var uiMods mui.Modifiers
		if mask&ModAlt != 0 {
			uiMods |= mui.Alt
		}
		if mask&ModControl != 0 {
			uiMods |= mui.Ctrl
		}
		if mask&ModShift != 0 {
			uiMods |= mui.Shift
		}
		if mask&ModWin != 0 {
			uiMods |= mui.Super
		}
		for _, rk := range recordableHotkeyKeys {
			if c.Shortcut(uiMods, rk.uiKey) {
				return mask, rk.vk, true
			}
		}
	}
	return 0, 0, false
}
