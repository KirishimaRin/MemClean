package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"memclean/internal/backend/memory"
)

type Config struct {
	General        GeneralConfig `json:"general"`
	Regions        memory.Region `json:"regions"`
	Auto           AutoConfig    `json:"auto"`
	Tray           TrayConfig    `json:"tray"`
	WarningPercent int           `json:"warningPercent"`
	DangerPercent  int           `json:"dangerPercent"`
	Hotkey         HotkeyConfig  `json:"hotkey"`
	ConfirmClean   bool          `json:"confirmClean"`
	Notifications  bool          `json:"notifications"`
	Logging        bool          `json:"logging"`
}

// Startup and UAC task state is read from the operating system.
type GeneralConfig struct {
	StartMinimized bool   `json:"startMinimized"`
	CloseToTray    bool   `json:"closeToTray"`
	AlwaysOnTop    bool   `json:"alwaysOnTop"`
	SingleInstance bool   `json:"singleInstance"`
	Theme          string `json:"theme"`
	Language       string `json:"language"`
}

type AutoConfig struct {
	PauseOnFullscreen bool `json:"pauseOnFullscreen"`
	ThresholdEnabled  bool `json:"thresholdEnabled"`
	ThresholdPercent  int  `json:"thresholdPercent"`
	IntervalEnabled   bool `json:"intervalEnabled"`
	IntervalMinutes   int  `json:"intervalMinutes"`
	CooldownSeconds   int  `json:"cooldownSeconds"`
}

type TrayConfig struct {
	ShowPercent       bool   `json:"showPercent"`
	UseColors         bool   `json:"useColors"`
	NormalColor       string `json:"normalColor"`
	WarningColor      string `json:"warningColor"`
	DangerColor       string `json:"dangerColor"`
	TextColor         string `json:"textColor"`
	BackgroundColor   string `json:"backgroundColor"`
	TransparentBg     bool   `json:"transparentBg"`
	RoundedCorners    bool   `json:"roundedCorners"`
	CornerRadius      int    `json:"cornerRadius"`
	ShowBorder        bool   `json:"showBorder"`
	FontStyle         string `json:"fontStyle"`
	RefreshIntervalMs int    `json:"refreshIntervalMs"`
	LeftClickAction   string `json:"leftClickAction"`
	DoubleClickAction string `json:"doubleClickAction"`
	MiddleClickAction string `json:"middleClickAction"`
}

type HotkeyConfig struct {
	Enabled    bool   `json:"enabled"`
	Modifiers  uint32 `json:"modifiers"` // MOD_ALT, CONTROL, SHIFT, WIN (bits 0..3)
	VirtualKey uint32 `json:"virtualKey"`
}

func DefaultConfig() Config {
	return Config{
		General: GeneralConfig{CloseToTray: true, SingleInstance: true, Theme: "system", Language: "zh-CN"},
		Regions: memory.WorkingSet | memory.SystemFileCache | memory.LowPriorityStandbyList,
		Auto:    AutoConfig{PauseOnFullscreen: true, ThresholdPercent: 80, IntervalMinutes: 30, CooldownSeconds: 60},
		Tray: TrayConfig{
			ShowPercent: true, UseColors: true, TransparentBg: true,
			TextColor: "#FFFFFF", BackgroundColor: "#1F2937", NormalColor: "#2F855A", WarningColor: "#D97706", DangerColor: "#DC2626",
			RoundedCorners: true, CornerRadius: 6, FontStyle: "bold_sans", RefreshIntervalMs: 1000,
			LeftClickAction: "toggle_main", DoubleClickAction: "clean_now", MiddleClickAction: "clean_now",
		},
		WarningPercent: 75, DangerPercent: 90,
		Hotkey:       HotkeyConfig{Enabled: true, Modifiers: 2, VirtualKey: 0x70}, // Ctrl+F1
		ConfirmClean: true, Notifications: true, Logging: true,
	}
}

func (c Config) Validate() error {
	switch {
	case c.Regions == 0 || c.Regions&^memory.All != 0:
		return fmt.Errorf("regions must select at least one supported bit (got %#x)", c.Regions)
	case c.Auto.ThresholdPercent < 1 || c.Auto.ThresholdPercent > 100:
		return errors.New("auto.thresholdPercent must be 1..100")
	case c.Auto.IntervalMinutes < 1 || c.Auto.IntervalMinutes > 1440:
		return errors.New("auto.intervalMinutes must be 1..1440")
	case c.Auto.CooldownSeconds < 1 || c.Auto.CooldownSeconds > 3600:
		return errors.New("auto.cooldownSeconds must be 1..3600")
	case c.WarningPercent < 1 || c.WarningPercent >= c.DangerPercent || c.DangerPercent > 100:
		return errors.New("thresholds must satisfy 1 <= warningPercent < dangerPercent <= 100")
	case c.Hotkey.Enabled && (c.Hotkey.Modifiers < 1 || c.Hotkey.Modifiers > 15 || c.Hotkey.VirtualKey < 1 || c.Hotkey.VirtualKey > 254):
		return errors.New("enabled hotkey requires modifiers in 1..15 and a virtual key in 1..254")
	case c.Tray.CornerRadius < 0 || c.Tray.CornerRadius > 14:
		return errors.New("tray.cornerRadius must be 0..14")
	case c.Tray.RefreshIntervalMs < 250 || c.Tray.RefreshIntervalMs > 10000:
		return errors.New("tray.refreshIntervalMs must be 250..10000")
	case !slices.Contains([]string{"system", "light", "dark"}, c.General.Theme):
		return fmt.Errorf("unknown theme %q", c.General.Theme)
	case !slices.Contains([]string{"en-US", "zh-CN"}, c.General.Language):
		return fmt.Errorf("unknown language %q", c.General.Language)
	case !slices.Contains([]string{"bold_sans", "compact_mono", "classic"}, c.Tray.FontStyle):
		return fmt.Errorf("unknown tray font %q", c.Tray.FontStyle)
	}
	for _, action := range []string{c.Tray.LeftClickAction, c.Tray.DoubleClickAction, c.Tray.MiddleClickAction} {
		if !slices.Contains([]string{"none", "toggle_main", "clean_now", "open_settings", "open_logs"}, action) {
			return fmt.Errorf("unknown tray action %q", action)
		}
	}
	colors := []string{c.Tray.BackgroundColor, c.Tray.NormalColor, c.Tray.WarningColor, c.Tray.DangerColor}
	if strings.TrimSpace(c.Tray.TextColor) != "" {
		colors = append(colors, c.Tray.TextColor)
	}
	for _, color := range colors {
		if len(color) != 7 || color[0] != '#' || strings.Trim(color[1:], "0123456789abcdefABCDEF") != "" {
			return fmt.Errorf("tray colors must use #RRGGBB (got %q)", color)
		}
	}
	return nil
}
