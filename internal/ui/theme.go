package ui

import (
	"fmt"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
)

// Palette holds semantic UI colors derived from the active MyGo UI theme.
type Palette struct {
	Theme          *mui.Theme
	CardBg         mui.Color
	CardBorder     mui.Color
	TrackBg        mui.Color
	BannerBg       mui.Color
	BannerBorder   mui.Color
	BannerText     mui.Color
	StatusBarBg    mui.Color
	NormalColor    mui.Color
	WarningColor   mui.Color
	DangerColor    mui.Color
	BadgeAdminBg   mui.Color
	BadgeAdminText mui.Color
	BadgeUserBg    mui.Color
	BadgeUserText  mui.Color
}

// ApplyThemeSource synchronizes MyGo's native title bar / menu theme with user settings.
func ApplyThemeSource(mode ThemeMode) {
	switch mode {
	case ThemeLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case ThemeDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

// ResolvePalette builds a compact, high-contrast MemClean palette that honors
// user theme selection (System/Light/Dark) and Windows desktop accessibility preferences.
func ResolvePalette(c *mui.Context, mode ThemeMode) Palette {
	dark := c.Theme().Dark
	switch mode {
	case ThemeLight:
		dark = false
	case ThemeDark:
		dark = true
	}

	var base *mui.Theme
	if dark {
		base = mui.DarkTheme()
		base.Background = mui.Hex("#181A1F")
		base.Surface = mui.Hex("#22252C")
		base.SurfaceHover = mui.Hex("#2A2E37")
		base.SurfacePressed = mui.Hex("#323742")
		base.Border = mui.Hex("#323742")
		base.Text = mui.Hex("#F1F5F9")
		base.TextMuted = mui.Hex("#9CA3AF")
		base.Success = mui.Hex("#34D399")
		base.Warning = mui.Hex("#FBBF24")
		base.Danger = mui.Hex("#F87171")
	} else {
		base = mui.LightTheme()
		base.Background = mui.Hex("#F3F5F8")
		base.Surface = mui.Hex("#FFFFFF")
		base.SurfaceHover = mui.Hex("#F1F5F9")
		base.SurfacePressed = mui.Hex("#E2E8F0")
		base.Border = mui.Hex("#DCE2EA")
		base.Text = mui.Hex("#1A202C")
		base.TextMuted = mui.Hex("#5A6577")
		base.Success = mui.Hex("#2F855A")
		base.Warning = mui.Hex("#D97706")
		base.Danger = mui.Hex("#DC2626")
	}

	base.Spacing = 3
	base.Radius = 7
	base.FontSize = 13

	themed := base.WithPreferences(c.Preferences())
	c.SetTheme(themed)

	if dark {
		return Palette{
			Theme:          themed,
			CardBg:         mui.Hex("#22252C"),
			CardBorder:     mui.Hex("#323742"),
			TrackBg:        mui.Hex("#2E333E"),
			BannerBg:       mui.Hex("#362B14"),
			BannerBorder:   mui.Hex("#6B4E16"),
			BannerText:     mui.Hex("#FDE68A"),
			StatusBarBg:    mui.Hex("#13151A"),
			NormalColor:    themed.Success,
			WarningColor:   themed.Warning,
			DangerColor:    themed.Danger,
			BadgeAdminBg:   mui.Hex("#1B3B2B"),
			BadgeAdminText: mui.Hex("#6EE7B7"),
			BadgeUserBg:    mui.Hex("#3B2E17"),
			BadgeUserText:  mui.Hex("#FCD34D"),
		}
	}
	return Palette{
		Theme:          themed,
		CardBg:         mui.Hex("#FFFFFF"),
		CardBorder:     mui.Hex("#DCE2EA"),
		TrackBg:        mui.Hex("#E5EAF1"),
		BannerBg:       mui.Hex("#FEF3C7"),
		BannerBorder:   mui.Hex("#F59E0B"),
		BannerText:     mui.Hex("#92400E"),
		StatusBarBg:    mui.Hex("#EAEFF5"),
		NormalColor:    themed.Success,
		WarningColor:   themed.Warning,
		DangerColor:    themed.Danger,
		BadgeAdminBg:   mui.Hex("#DCFCE7"),
		BadgeAdminText: mui.Hex("#166534"),
		BadgeUserBg:    mui.Hex("#FEF3C7"),
		BadgeUserText:  mui.Hex("#92400E"),
	}
}

// LevelColor returns the semantic color for a classified memory usage level.
func (p Palette) LevelColor(lvl UsageLevel) mui.Color {
	switch lvl {
	case LevelDanger:
		return p.DangerColor
	case LevelWarning:
		return p.WarningColor
	default:
		return p.NormalColor
	}
}

// ColorToHex converts a ui.Color to an uppercase #RRGGBB string.
func ColorToHex(c mui.Color) string {
	s := c.SRGB()
	return fmt.Sprintf("#%02X%02X%02X", s.R, s.G, s.B)
}

// HexToUIColor parses a #RRGGBB string into ui.Color, falling back on invalid input.
func HexToUIColor(hex string, fallback mui.Color) mui.Color {
	if !IsValidHexColor(hex) {
		return fallback
	}
	return mui.Hex(hex)
}
