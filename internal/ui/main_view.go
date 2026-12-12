package ui

import (
	"fmt"
	"strings"

	mui "github.com/egoist/mygo/ui"
)

// uiPage selects the active page rendered inside the single MemClean window.
type uiPage int

const (
	pageMonitor uiPage = iota
	pageSettings
)

// MainViewActions connects UI button/modal interactions in MainView to the controller.
type MainViewActions struct {
	OnRequestClean    func(src CleanSource)
	OnConfirmClean    func(dontAskAgain bool)
	OnToggleAlwaysTop func(enabled bool)
	OnOpenSettings    func()
	OnCloseSettings   func()
	OnOpenLogs        func()
	OnClearLogs       func()
	OnCopyLogs        func(text string)
	OnExportLogs      func()
	OnOpenDataDir     func()
	OnDismissRecovery func()
	OnToggleTopProcs  func(open bool)
	OnRequestElevate  func()
	OnRefresh         func()
}

// MainView renders the single-window MemClean UI: integrated Windows 11 title bar,
// page switching between Monitor and embedded Settings, and shared modal overlays.
type MainView struct {
	store    *Store
	settings *SettingsView
	actions  MainViewActions

	activePage   uiPage
	TopProcsOpen bool

	// Shared modal overlays (reachable from both Monitor and Settings pages).
	ConfirmOpen    bool
	ConfirmDontAsk bool
	ConfirmSource  CleanSource
	LogsOpen       bool
	AboutOpen      bool
	ElevateOpen    bool

	pendingToast string
}

// NewMainView constructs a MainView bound to a Store and embedded SettingsView.
func NewMainView(store *Store, settings *SettingsView, actions MainViewActions) *MainView {
	return &MainView{
		store:    store,
		settings: settings,
		actions:  actions,
	}
}

// ShowSettingsPage switches the single window into the embedded Settings page.
func (v *MainView) ShowSettingsPage() {
	if v.settings != nil {
		v.settings.Enter()
	}
	v.activePage = pageSettings
}

// ShowMonitorPage returns the single window to the primary Monitor page.
func (v *MainView) ShowMonitorPage() {
	if v.settings != nil {
		v.settings.ReleasePreviewBitmaps()
	}
	v.activePage = pageMonitor
}

// InSettings reports whether the embedded settings page is currently displayed.
func (v *MainView) InSettings() bool {
	return v.activePage == pageSettings
}

// ShowToast queues a short in-window toast message for the next frame.
func (v *MainView) ShowToast(msg string) {
	v.pendingToast = msg
}

// View builds the full single-window native UI frame.
func (v *MainView) View(c *mui.Context) {
	st := v.store.State()
	cfg := st.Settings
	activeLang := cfg.General.Language
	activeTheme := cfg.General.Theme
	if v.activePage == pageSettings && v.settings != nil {
		activeLang = v.settings.draft.General.Language
		activeTheme = v.settings.draft.General.Theme
	}
	tr := StringsFor(activeLang)
	pal := ResolvePalette(c, activeTheme)
	t := pal.Theme

	if v.pendingToast != "" {
		c.Toast(v.pendingToast)
		v.pendingToast = ""
	}

	// Global in-window shortcuts.
	if v.activePage == pageSettings {
		if (v.settings == nil || !v.settings.IsRecordingHotkey()) && c.Shortcut(0, mui.KeyEscape) {
			v.ShowMonitorPage()
			if v.actions.OnCloseSettings != nil {
				v.actions.OnCloseSettings()
			}
		}
	} else {
		if c.Shortcut(0, mui.KeyF5) && v.actions.OnRefresh != nil {
			v.actions.OnRefresh()
		}
		if c.Shortcut(0, mui.KeyF2) || c.Shortcut(mui.Ctrl, mui.KeyComma) {
			v.ShowSettingsPage()
			if v.actions.OnOpenSettings != nil {
				v.actions.OnOpenSettings()
			}
		}
		if c.Shortcut(mui.Ctrl, mui.KeyL) {
			v.LogsOpen = true
			if v.actions.OnOpenLogs != nil {
				v.actions.OnOpenLogs()
			}
		}
	}

	mui.Column(c).Fill().Background(t.Background).Children(func() {
		// Fixed non-shrinking integrated Windows 11 draggable title bar.
		v.renderTitleBar(c, cfg, pal, tr)

		if v.activePage == pageSettings && v.settings != nil {
			v.settings.RenderEmbedded(c, st, pal, tr)
		} else {
			v.renderMonitorBody(c, st, cfg, pal, tr)
		}
	})

	// Shared root-level dialogs (active on both Monitor and Settings pages).
	v.renderConfirmModal(c, st, pal, tr)
	v.renderLogsModal(c, st, pal, tr)
	v.renderAboutModal(c, st, pal, tr)
	v.renderElevateModal(c, st, pal, tr)
}

func (v *MainView) renderTitleBar(c *mui.Context, cfg Settings, pal Palette, tr Strings) {
	t := pal.Theme
	bar := c.TitleBar()
	h := max(bar.Height, 36)
	padLeft := bar.Left + 12
	padRight := bar.Right + 8

	mui.Row(c.Key("main-titlebar")).
		Shrink(0).
		Height(h).
		Padding(0, padRight, 0, padLeft).
		Gap(6).
		Background(t.Background).
		AlignItems(mui.Center).
		DragWindow().
		Children(func() {
			if v.activePage == pageSettings {
				if titleBarIconButton(c, "tb-back", iconBack, tr.BtnBack, tr.BtnBack+" (Esc)", false, t).Clicked() {
					v.ShowMonitorPage()
					if v.actions.OnCloseSettings != nil {
						v.actions.OnCloseSettings()
					}
				}
				mui.Text(c, tr.SettingsTitle).FontSize(12.5).Bold().TextColor(t.Text).SingleLine()
				if v.settings != nil && v.settings.HasUnsavedChanges() {
					mui.Badge(c, tr.UnsavedBadge).FontSize(10).Background(pal.BadgeUserBg).TextColor(pal.BadgeUserText)
				}
				mui.Spacer(c)
				mui.Row(c.Key("titlebar-settings-actions")).Gap(2).AlignItems(mui.Center).Children(func() {
					if titleBarIconButton(c, "tb-pin-s", iconPin, tr.MenuAlwaysOnTop, tr.MenuAlwaysOnTop, cfg.General.AlwaysOnTop, t).Clicked() {
						if v.actions.OnToggleAlwaysTop != nil {
							v.actions.OnToggleAlwaysTop(!cfg.General.AlwaysOnTop)
						}
					}
				})
				return
			}

			mui.Icon(c, iconAppMark).FontSize(14).TextColor(t.Accent)
			mui.Text(c, tr.AppName).FontSize(12.5).Bold().TextColor(t.Text).SingleLine()

			mui.Spacer(c)

			// Compact ghost icon actions positioned cleanly left of native window controls.
			mui.Row(c.Key("titlebar-actions")).Gap(2).AlignItems(mui.Center).Children(func() {
				if titleBarIconButton(c, "tb-pin", iconPin, tr.MenuAlwaysOnTop, tr.MenuAlwaysOnTop, cfg.General.AlwaysOnTop, t).Clicked() {
					if v.actions.OnToggleAlwaysTop != nil {
						v.actions.OnToggleAlwaysTop(!cfg.General.AlwaysOnTop)
					}
				}
				if titleBarIconButton(c, "tb-logs", iconLogs, tr.BtnLogs, tr.LogsTitle+" (Ctrl+L)", v.LogsOpen, t).Clicked() {
					v.LogsOpen = true
					if v.actions.OnOpenLogs != nil {
						v.actions.OnOpenLogs()
					}
				}
				if titleBarIconButton(c, "tb-settings", iconSettings, tr.BtnSettings, tr.SettingsTitle+" (Ctrl+,)", false, t).Clicked() {
					v.ShowSettingsPage()
					if v.actions.OnOpenSettings != nil {
						v.actions.OnOpenSettings()
					}
				}
				if titleBarIconButton(c, "tb-about", iconInfo, tr.AboutTitle, tr.AboutTitle, v.AboutOpen, t).Clicked() {
					v.AboutOpen = true
				}
			})
		})
}

func (v *MainView) renderMonitorBody(c *mui.Context, st StoreState, cfg Settings, pal Palette, tr Strings) {
	// Main scrollable content area (fits cleanly without scroll at default size).
	mui.Scroll(c.Key("monitor-scroll")).
		Grow(1).
		Shrink(1).
		MinHeight(0).
		Clip().
		Padding(4, 14, 12, 14).
		Gap(9).
		Children(func() {
			if !st.Privilege.IsAdmin {
				v.renderAdminBanner(c, st, pal, tr)
			}
			if len(st.RecoveryNotices) > 0 && !st.RecoveryDismissed {
				v.renderRecoveryBanner(c, st.RecoveryNotices, pal, tr)
			}

			v.renderMemoryCard(c, "phys", tr.PhysicalMemory, st.Snapshot.Physical, cfg.WarningPercent, cfg.DangerPercent, pal, tr)
			v.renderMemoryCard(c, "page", tr.PageFile, st.Snapshot.PageFile, cfg.WarningPercent, cfg.DangerPercent, pal, tr)
			v.renderWorkingSetCard(c, tr.SystemWorkingSet, EffectiveWorkingSet(st.Snapshot), pal, tr)

			// Focused primary action button
			mui.Row(c).Margin(2, 0, 0, 0).Children(func() {
				cleanLabel := tr.BtnCleanMemory
				if st.Cleaning {
					cleanLabel = tr.BtnCleaning
				}
				if mui.PrimaryButton(c.Key("btn-clean"), cleanLabel).
					Grow(1).
					Height(34).
					Disabled(st.Cleaning).
					Clicked() {
					if v.actions.OnRequestClean != nil {
						v.actions.OnRequestClean(CleanSourceManual)
					}
				}
			})

			// On-demand collapsible Top 5 high-memory process list (collapsed = zero sampling).
			v.renderTopProcessesDrawer(c, st, pal, tr)

			if st.LastError != "" {
				mui.Row(c).Padding(6, 10).Radius(6).
					Background(pal.BannerBg).Border(1, pal.BannerBorder).Children(func() {
					mui.Text(c, st.LastError).FontSize(11).TextColor(pal.BannerText)
				})
			}
		})

	// Bottom compact status bar
	v.renderStatusBar(c, st, pal, tr)
}

func (v *MainView) renderAdminBanner(c *mui.Context, st StoreState, pal Palette, tr Strings) {
	title := tr.AdminBannerTitle
	desc := tr.AdminBannerDesc
	if st.StartupMismatchBanner {
		title = tr.MismatchBannerTitle
		desc = tr.MismatchBannerDesc
	}
	mui.Row(c.Key("admin-banner")).
		Padding(8, 10).
		Gap(8).
		Radius(7).
		Background(pal.BannerBg).
		Border(1, pal.BannerBorder).
		AlignItems(mui.Center).
		Children(func() {
			mui.Column(c).Grow(1).Gap(2).Children(func() {
				mui.Text(c, title).FontSize(12).Bold().TextColor(pal.BannerText)
				mui.Text(c, desc).FontSize(11).TextColor(pal.BannerText)
			})
			if mui.Button(c.Key("btn-elevate-banner"), tr.BtnElevateNow).Clicked() {
				if v.actions.OnRequestElevate != nil {
					v.actions.OnRequestElevate()
				}
			}
		})
}

func (v *MainView) renderMemoryCard(
	c *mui.Context,
	key string,
	title string,
	u MemoryUsage,
	warnPct int,
	dangerPct int,
	pal Palette,
	tr Strings,
) {
	t := pal.Theme
	lvl := ClassifyLevel(u.Percent, warnPct, dangerPct)
	lvlColor := pal.LevelColor(lvl)

	mui.Column(c.Key("card-"+key)).
		Padding(10, 12).
		Gap(6).
		Radius(8).
		Background(pal.CardBg).
		Border(1, pal.CardBorder).
		Children(func() {
			mui.Row(c).AlignItems(mui.Center).Children(func() {
				mui.Text(c, title).FontSize(12.5).Bold().TextColor(t.Text).Grow(1)
				mui.Text(c, FormatPercent(u.Percent)).
					FontSize(15).
					Bold().
					FontFeatures("tnum").
					TextColor(lvlColor)
			})

			mui.Meter(c.Key("meter-"+key), u.Percent, 0, 100, &mui.MeterLevels{
				Warning:       float64(warnPct),
				Critical:      float64(dangerPct),
				NormalColor:   pal.NormalColor,
				WarningColor:  pal.WarningColor,
				CriticalColor: pal.DangerColor,
			}).Background(pal.TrackBg).Height(8).Radius(4).Label(title)

			mui.Row(c).Gap(8).Children(func() {
				metricCell(c, tr.LabelUsed, FormatBytes(u.Used), t)
				metricCell(c, tr.LabelFree, FormatBytes(u.Available), t)
				metricCell(c, tr.LabelTotal, FormatBytes(u.Total), t)
			})
		})
}

func (v *MainView) renderRecoveryBanner(c *mui.Context, notices []RecoveryNotice, pal Palette, tr Strings) {
	var backedUp, readOnly []string
	for _, n := range notices {
		name := n.File
		if name == "" {
			name = "data"
		}
		if n.BackupPath == "" {
			readOnly = append(readOnly, name)
		} else {
			backedUp = append(backedUp, name)
		}
	}
	var desc string
	if len(readOnly) > 0 {
		desc = fmt.Sprintf(tr.RecoveryBannerReadOnly, strings.Join(readOnly, ", "))
	} else {
		desc = fmt.Sprintf(tr.RecoveryBannerBackup, strings.Join(backedUp, ", "))
	}
	mui.Column(c.Key("recovery-banner")).
		Padding(8, 10).
		Gap(6).
		Radius(7).
		Background(pal.BannerBg).
		Border(1, pal.BannerBorder).
		Children(func() {
			mui.Text(c, tr.RecoveryBannerTitle).FontSize(12).Bold().TextColor(pal.BannerText)
			mui.Text(c, desc).FontSize(11).TextColor(pal.BannerText)
			mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
				if mui.Button(c.Key("btn-recovery-dir"), tr.BtnOpenDataDir).Clicked() {
					if v.actions.OnOpenDataDir != nil {
						v.actions.OnOpenDataDir()
					}
				}
				if mui.Button(c.Key("btn-recovery-dismiss"), tr.BtnDismiss).Clicked() {
					if v.actions.OnDismissRecovery != nil {
						v.actions.OnDismissRecovery()
					}
				}
			})
		})
}

func (v *MainView) renderWorkingSetCard(c *mui.Context, title string, ws WorkingSetStats, pal Palette, tr Strings) {
	t := pal.Theme
	mui.Column(c.Key("card-sysws")).
		Padding(9, 12).
		Gap(6).
		Radius(8).
		Background(pal.CardBg).
		Border(1, pal.CardBorder).
		Children(func() {
			mui.Row(c).AlignItems(mui.Baseline).Children(func() {
				mui.Text(c, title).FontSize(12.5).Bold().TextColor(t.Text).Grow(1)
				mui.Text(c, FormatBytes(ws.CurrentBytes)).
					FontSize(14).
					Bold().
					FontFeatures("tnum").
					TextColor(t.Text)
			})
			mui.Row(c).Gap(12).Children(func() {
				metricCell(c, tr.LabelCurrent, FormatBytes(ws.CurrentBytes), t)
				metricCell(c, tr.LabelPeak, FormatBytes(ws.PeakBytes), t)
			})
		})
}

func (v *MainView) renderTopProcessesDrawer(c *mui.Context, st StoreState, pal Palette, tr Strings) {
	t := pal.Theme
	mui.Column(c.Key("top-procs-card")).
		Padding(7, 10).
		Gap(6).
		Radius(8).
		Background(pal.CardBg).
		Border(1, pal.CardBorder).
		Children(func() {
			arrow := "▸"
			if v.TopProcsOpen {
				arrow = "▾"
			}
			if mui.Row(c.Key("top-procs-toggle")).
				Gap(6).
				AlignItems(mui.Center).
				Cursor(mui.CursorPointer).
				Role(mui.RoleDisclosure).
				Label(tr.TopProcTitle).
				Children(func() {
					mui.Text(c, arrow).FontSize(11).TextColor(t.TextMuted)
					mui.Text(c, tr.TopProcTitle).FontSize(12).FontWeight(600).TextColor(t.Text).Grow(1)
				}).Clicked() {
				v.TopProcsOpen = !v.TopProcsOpen
				if v.actions.OnToggleTopProcs != nil {
					v.actions.OnToggleTopProcs(v.TopProcsOpen)
				}
			}

			if !v.TopProcsOpen {
				return
			}

			mui.Divider(c)
			switch {
			case st.TopProcessesLoading && len(st.TopProcesses) == 0:
				mui.Text(c, tr.TopProcLoading).FontSize(11).TextColor(t.TextMuted)
			case st.TopProcessesError != "":
				mui.Text(c, st.TopProcessesError).FontSize(11).TextColor(pal.WarningColor)
			case len(st.TopProcesses) == 0:
				mui.Text(c, tr.TopProcEmpty).FontSize(11).TextColor(t.TextMuted)
			default:
				for i, p := range st.TopProcesses {
					mui.Row(c.Key(fmt.Sprintf("proc-%d-%d", i, p.PID))).Gap(8).AlignItems(mui.Center).Children(func() {
						mui.Text(c, p.Name).FontSize(11.5).TextColor(t.Text).Grow(1).SingleLine()
						mui.Text(c, FormatBytes(p.WorkingSetBytes)).
							FontSize(11.5).
							Bold().
							FontFeatures("tnum").
							TextColor(t.TextMuted)
					})
				}
			}
		})
}

func metricCell(c *mui.Context, label, value string, t *mui.Theme) {
	mui.Row(c).Grow(1).Gap(4).AlignItems(mui.Baseline).Children(func() {
		mui.Text(c, label+":").FontSize(11).TextColor(t.TextMuted)
		mui.Text(c, value).FontSize(11.5).Bold().FontFeatures("tnum").TextColor(t.Text)
	})
}

func (v *MainView) renderStatusBar(c *mui.Context, st StoreState, pal Palette, tr Strings) {
	t := pal.Theme
	mui.Row(c.Key("status-bar")).
		Shrink(0).
		Padding(6, 12).
		Gap(8).
		Background(pal.StatusBarBg).
		BorderWidth(1, 0, 0, 0).
		BorderColor(pal.CardBorder).
		AlignItems(mui.Center).
		Children(func() {
			statusText := tr.StatusReady
			if st.LastClean != nil {
				switch {
				case st.LastClean.Outcome == OutcomeDenied:
					statusText = tr.StatusCleanDenied
				case st.LastClean.Outcome == OutcomeFailed:
					statusText = tr.StatusCleanFailed
				case st.LastClean.ComparisonUnavailable:
					statusText = fmt.Sprintf(
						tr.StatusNoComparison,
						st.LastClean.Timestamp.Format("15:04:05"),
					)
				default:
					statusText = fmt.Sprintf(
						tr.StatusLastCleaned,
						FormatBytes(st.LastClean.ReleasedBytes),
						st.LastClean.Timestamp.Format("15:04:05"),
					)
				}
			}
			mui.Text(c, statusText).
				Grow(1).
				FontSize(11).
				FontFeatures("tnum").
				SingleLine().
				TextColor(t.TextMuted)

			mui.Badge(c, FormatAutoStatusSummary(st.Settings.Auto, st.AutoStatus, st.Settings.General.Language)).
				FontSize(10.5)

			if st.Privilege.IsAdmin {
				mui.Badge(c, tr.BadgeAdmin).
					FontSize(10.5).
					Background(pal.BadgeAdminBg).
					TextColor(pal.BadgeAdminText)
			} else {
				mui.Badge(c, tr.BadgeStandard).
					FontSize(10.5).
					Background(pal.BadgeUserBg).
					TextColor(pal.BadgeUserText)
			}
		})
}

func (v *MainView) renderConfirmModal(c *mui.Context, st StoreState, pal Palette, tr Strings) {
	mui.Modal(c.Key("modal-confirm"), &v.ConfirmOpen, func() {
		t := pal.Theme
		mui.Column(c).Width(330).Gap(10).Children(func() {
			mui.Text(c, tr.ConfirmTitle).FontSize(15).Bold().TextColor(t.Text)
			msg := fmt.Sprintf(
				tr.ConfirmMessage,
				st.Settings.Regions.Count(),
				FormatPercent(st.Snapshot.Physical.Percent),
			)
			mui.Text(c, msg).FontSize(12.5).TextColor(t.TextMuted)

			mui.Checkbox(c.Key("confirm-dont-ask"), &v.ConfirmDontAsk, tr.ConfirmDontAsk)

			mui.Row(c).Gap(8).Justify(mui.End).Margin(4, 0, 0, 0).Children(func() {
				if mui.Button(c.Key("confirm-cancel"), tr.BtnCancel).Clicked() {
					v.ConfirmOpen = false
				}
				if mui.PrimaryButton(c.Key("confirm-ok"), tr.ConfirmProceed).Clicked() {
					dontAsk := v.ConfirmDontAsk
					v.ConfirmOpen = false
					if v.actions.OnConfirmClean != nil {
						v.actions.OnConfirmClean(dontAsk)
					}
				}
			})
		})
	})
}

func (v *MainView) renderLogsModal(c *mui.Context, st StoreState, pal Palette, tr Strings) {
	mui.Modal(c.Key("modal-logs"), &v.LogsOpen, func() {
		t := pal.Theme
		var totalFreed uint64
		for _, e := range st.Logs {
			totalFreed += e.ReleasedBytes
		}
		mui.Column(c).Width(376).Height(340).Gap(8).Children(func() {
			mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
				mui.Text(c, tr.LogsTitle).FontSize(15).Bold().Grow(1)
				if mui.Button(c.Key("logs-copy"), tr.BtnCopyLogs).Disabled(len(st.Logs) == 0).Clicked() {
					if v.actions.OnCopyLogs != nil {
						v.actions.OnCopyLogs(FormatLogsPlainText(st.Logs, st.Settings.General.Language))
					}
					c.Toast(tr.CopiedToast)
				}
				if mui.Button(c.Key("logs-export"), tr.BtnExportLogs).Disabled(len(st.Logs) == 0).Clicked() {
					if v.actions.OnExportLogs != nil {
						v.actions.OnExportLogs()
					}
				}
			})

			mui.Row(c).Padding(5, 8).Radius(6).Background(pal.StatusBarBg).AlignItems(mui.Center).Children(func() {
				mui.Text(c, fmt.Sprintf(tr.LogsSummary, len(st.Logs), FormatBytes(totalFreed))).
					FontSize(11.5).FontFeatures("tnum").TextColor(t.TextMuted)
			})

			mui.Divider(c)

			mui.Scroll(c).Grow(1).Shrink(1).MinHeight(0).Clip().Gap(6).Children(func() {
				if len(st.Logs) == 0 {
					mui.Text(c, tr.LogsEmpty).FontSize(12).TextColor(t.TextMuted)
					return
				}
				for _, entry := range st.Logs {
					v.renderLogRow(c, entry, pal, tr)
				}
			})

			mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
				if mui.Button(c.Key("logs-datadir"), tr.BtnOpenDataDir).Clicked() {
					if v.actions.OnOpenDataDir != nil {
						v.actions.OnOpenDataDir()
					}
				}
				if mui.Button(c.Key("logs-clear"), tr.BtnClearLogs).Disabled(len(st.Logs) == 0).Clicked() {
					if v.actions.OnClearLogs != nil {
						v.actions.OnClearLogs()
					}
				}
				mui.Spacer(c)
				if mui.PrimaryButton(c.Key("logs-close"), tr.BtnOK).Clicked() {
					v.LogsOpen = false
				}
			})
		})
	})
}

func (v *MainView) renderLogRow(c *mui.Context, entry CleanLogEntry, pal Palette, tr Strings) {
	t := pal.Theme
	srcLabel := tr.SourceLabels[entry.Source]
	if srcLabel == "" {
		srcLabel = string(entry.Source)
	}
	deltaColor := pal.NormalColor
	deltaText := "+" + FormatBytes(entry.ReleasedBytes)
	switch entry.Outcome {
	case OutcomeDenied:
		deltaColor = pal.WarningColor
		deltaText = tr.StatusCleanDenied
	case OutcomeFailed:
		deltaColor = pal.DangerColor
		deltaText = tr.StatusCleanFailed
	case OutcomePartial:
		deltaColor = pal.WarningColor
	}
	mui.Column(c.Key(entry.ID)).
		Padding(7, 9).
		Gap(2).
		Radius(6).
		Background(pal.CardBg).
		Border(1, pal.CardBorder).
		Children(func() {
			mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
				mui.Text(c, entry.Timestamp.Format("15:04:05")).FontSize(11).FontFeatures("tnum").TextColor(t.TextMuted)
				mui.Badge(c, srcLabel).FontSize(10)
				mui.Spacer(c)
				mui.Text(c, deltaText).FontSize(11.5).Bold().FontFeatures("tnum").TextColor(deltaColor)
			})
			mui.Textf(c, "%s: %s → %s",
				tr.PhysicalShort,
				FormatPercent(entry.BeforePercent),
				FormatPercent(entry.AfterPercent),
			).FontSize(11).FontFeatures("tnum").TextColor(t.TextMuted)
			if strings.TrimSpace(entry.Message) != "" {
				mui.Text(c, entry.Message).FontSize(10.5).TextColor(pal.WarningColor)
			}
		})
}

func (v *MainView) renderAboutModal(c *mui.Context, st StoreState, pal Palette, tr Strings) {
	mui.Modal(c.Key("modal-about"), &v.AboutOpen, func() {
		t := pal.Theme
		mui.Column(c).Width(320).Gap(8).Children(func() {
			mui.Text(c, tr.AboutTitle).FontSize(16).Bold()
			mui.Text(c, tr.AboutDesc).FontSize(12.5).TextColor(t.Text)
			mui.Text(c, tr.AboutStack).FontSize(11.5).TextColor(t.TextMuted)
			mui.Divider(c)
			integrity := st.Privilege.ProcessIntegrity
			if integrity == "" {
				if st.Privilege.IsAdmin {
					integrity = tr.BadgeAdmin
				} else {
					integrity = tr.BadgeStandard
				}
			}
			mui.Textf(c, "%s: %s", tr.SectionPrivilege, integrity).FontSize(11.5).TextColor(t.TextMuted)
			mui.Row(c).Justify(mui.End).Margin(6, 0, 0, 0).Children(func() {
				if mui.PrimaryButton(c.Key("about-ok"), tr.BtnOK).Clicked() {
					v.AboutOpen = false
				}
			})
		})
	})
}

func (v *MainView) renderElevateModal(c *mui.Context, st StoreState, pal Palette, tr Strings) {
	mui.Modal(c.Key("modal-elevate"), &v.ElevateOpen, func() {
		t := pal.Theme
		mui.Column(c).Width(340).Gap(10).Children(func() {
			mui.Text(c, tr.ElevateTitle).FontSize(15).Bold()
			if st.Privilege.IsAdmin {
				mui.Text(c, tr.PrivAdminDetail).FontSize(12.5).TextColor(pal.NormalColor)
				mui.Row(c).Justify(mui.End).Children(func() {
					if mui.PrimaryButton(c.Key("elev-ok"), tr.BtnOK).Clicked() {
						v.ElevateOpen = false
					}
				})
				return
			}
			mui.Text(c, tr.ElevateBody).FontSize(12.5).TextColor(t.TextMuted)
			if len(st.Privilege.MissingPrivileges) > 0 {
				mui.Text(c, strings.Join(st.Privilege.MissingPrivileges, ", ")).
					FontSize(11).
					Font("monospace").
					TextColor(pal.WarningColor)
			}
			mui.Row(c).Gap(8).Justify(mui.End).Children(func() {
				if mui.Button(c.Key("elev-cancel"), tr.BtnCancel).Clicked() {
					v.ElevateOpen = false
				}
				if mui.PrimaryButton(c.Key("elev-run"), tr.BtnElevateNow).Clicked() {
					v.ElevateOpen = false
					if v.actions.OnRequestElevate != nil {
						v.actions.OnRequestElevate()
					}
				}
			})
		})
	})
}
