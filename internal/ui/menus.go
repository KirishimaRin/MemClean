package ui

import (
	"time"

	"github.com/egoist/mygo"
)

// MenuCallbacks routes system tray context menu clicks into App.
type MenuCallbacks struct {
	OnShowHide        func()
	OnCleanNow        func(src CleanSource)
	OnToggleRegion    func(mask RegionMask)
	OnToggleAutoClean func(enabled bool)
	OnPauseAutoClean  func(minutes int)
	OnResumeAutoClean func()
	OnToggleAlwaysTop func(enabled bool)
	OnToggleStartup   func(enabled bool)
	OnToggleSkipUAC   func(enabled bool)
	OnRefresh         func()
	OnSetTheme        func(mode ThemeMode)
	OnSetLanguage     func(lang Language)
	OnOpenSettings    func()
	OnOpenLogs        func()
	OnOpenPrivilege   func()
	OnOpenAbout       func()
	OnQuit            func()
}

// BuildTrayMenu creates the dynamic Windows system tray right-click context menu.
func BuildTrayMenu(cfg Settings, status AutoCleanStatus, cb MenuCallbacks) *mygo.Menu {
	tr := StringsFor(cfg.General.Language)
	autoOn := cfg.Auto.ThresholdEnabled || cfg.Auto.IntervalEnabled
	isPaused := status.PermissionPaused || (!status.PausedUntil.IsZero() && status.PausedUntil.After(time.Now()))

	regionItems := make([]*mygo.MenuItem, 0, len(AllRegions))
	for _, r := range AllRegions {
		mask := r.Mask
		regionItems = append(regionItems, &mygo.MenuItem{
			ID:      "tray.region." + r.ID,
			Label:   tr.RegionNames[mask],
			Type:    mygo.MenuItemCheckbox,
			Checked: cfg.Regions.Has(mask),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.OnToggleRegion != nil {
					cb.OnToggleRegion(mask)
				}
			},
		})
	}

	items := []*mygo.MenuItem{
		{
			ID:    "tray.show",
			Label: tr.MenuShowHide,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.OnShowHide != nil {
					cb.OnShowHide()
				}
			},
		},
		{
			ID:    "tray.clean",
			Label: tr.MenuCleanNow,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.OnCleanNow != nil {
					cb.OnCleanNow(CleanSourceTray)
				}
			},
		},
		mygo.Separator(),
		{
			ID:      "tray.regions",
			Label:   tr.MenuCleanRegions,
			Submenu: regionItems,
		},
		{
			ID:      "tray.auto",
			Label:   tr.MenuAutoClean,
			Type:    mygo.MenuItemCheckbox,
			Checked: autoOn,
			Click: func(item *mygo.MenuItem, _ *mygo.Window) {
				if cb.OnToggleAutoClean != nil {
					cb.OnToggleAutoClean(item.Checked)
				}
			},
		},
	}

	if autoOn {
		if isPaused {
			items = append(items, &mygo.MenuItem{
				ID:    "tray.auto.resume",
				Label: tr.MenuResumeAuto,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if cb.OnResumeAutoClean != nil {
						cb.OnResumeAutoClean()
					}
				},
			})
		}
		items = append(items,
			&mygo.MenuItem{
				ID:    "tray.auto.pause15",
				Label: tr.MenuPause15m,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if cb.OnPauseAutoClean != nil {
						cb.OnPauseAutoClean(15)
					}
				},
			},
			&mygo.MenuItem{
				ID:    "tray.auto.pause60",
				Label: tr.MenuPause1h,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if cb.OnPauseAutoClean != nil {
						cb.OnPauseAutoClean(60)
					}
				},
			},
		)
	}

	items = append(items,
		&mygo.MenuItem{
			ID:      "tray.top",
			Label:   tr.MenuAlwaysOnTop,
			Type:    mygo.MenuItemCheckbox,
			Checked: cfg.General.AlwaysOnTop,
			Click: func(item *mygo.MenuItem, _ *mygo.Window) {
				if cb.OnToggleAlwaysTop != nil {
					cb.OnToggleAlwaysTop(item.Checked)
				}
			},
		},
		mygo.Separator(),
		&mygo.MenuItem{
			ID:    "tray.settings",
			Label: tr.MenuPreferences,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.OnOpenSettings != nil {
					cb.OnOpenSettings()
				}
			},
		},
		&mygo.MenuItem{
			ID:    "tray.logs",
			Label: tr.MenuLogs,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.OnOpenLogs != nil {
					cb.OnOpenLogs()
				}
			},
		},
		mygo.Separator(),
		&mygo.MenuItem{
			ID:    "tray.exit",
			Label: tr.MenuExit,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.OnQuit != nil {
					cb.OnQuit()
				}
			},
		},
	)

	return mygo.NewMenu(items)
}
