package ui

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// UsageLevel classifies a memory percentage against warning/danger thresholds.
type UsageLevel int

const (
	LevelNormal UsageLevel = iota
	LevelWarning
	LevelDanger
)

// ClassifyLevel returns Normal, Warning, or Danger based on configured thresholds.
func ClassifyLevel(percent float64, warningPct, dangerPct int) UsageLevel {
	p := int(math.Round(percent))
	if p >= dangerPct {
		return LevelDanger
	}
	if p >= warningPct {
		return LevelWarning
	}
	return LevelNormal
}

// ClampPercent rounds and clamps a percentage into [0, 100].
func ClampPercent(percent float64) int {
	p := int(math.Round(percent))
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

// FormatBytes formats a byte count into a concise human-readable binary unit string.
func FormatBytes(b uint64) string {
	const (
		kib = 1024.0
		mib = kib * 1024.0
		gib = mib * 1024.0
		tib = gib * 1024.0
	)
	v := float64(b)
	switch {
	case v >= tib:
		return fmt.Sprintf("%.2f TB", v/tib)
	case v >= gib:
		return fmt.Sprintf("%.2f GB", v/gib)
	case v >= mib:
		return fmt.Sprintf("%.1f MB", v/mib)
	case v >= kib:
		return fmt.Sprintf("%.0f KB", v/kib)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

// FormatPercent formats a memory percentage as whole integer percentage (e.g. "67%").
func FormatPercent(p float64) string {
	return fmt.Sprintf("%d%%", ClampPercent(p))
}

// IsValidHexColor validates a strict #RRGGBB color string.
func IsValidHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isLower := c >= 'a' && c <= 'f'
		isUpper := c >= 'A' && c <= 'F'
		if !isDigit && !isLower && !isUpper {
			return false
		}
	}
	return true
}

// HotkeyKeyOption maps a display name to a Windows Virtual-Key code.
type HotkeyKeyOption struct {
	Name string
	VK   uint32
}

// HotkeyKeyOptions lists selectable primary keys for the global clean hotkey.
var HotkeyKeyOptions = []HotkeyKeyOption{
	{Name: "F1", VK: 0x70},
	{Name: "F2", VK: 0x71},
	{Name: "F3", VK: 0x72},
	{Name: "F4", VK: 0x73},
	{Name: "F5", VK: 0x74},
	{Name: "F6", VK: 0x75},
	{Name: "F7", VK: 0x76},
	{Name: "F8", VK: 0x77},
	{Name: "F9", VK: 0x78},
	{Name: "F10", VK: 0x79},
	{Name: "F11", VK: 0x7A},
	{Name: "F12", VK: 0x7B},
	{Name: "C", VK: 0x43},
	{Name: "M", VK: 0x4D},
	{Name: "R", VK: 0x52},
	{Name: "Space", VK: 0x20},
}

// HotkeyKeyNames returns just the option display labels for ui.Select.
func HotkeyKeyNames() []string {
	out := make([]string, len(HotkeyKeyOptions))
	for i, opt := range HotkeyKeyOptions {
		out[i] = opt.Name
	}
	return out
}

// VirtualKeyName converts a Windows virtual key code into a MyGo accelerator key name.
func VirtualKeyName(vk uint32) string {
	for _, opt := range HotkeyKeyOptions {
		if opt.VK == vk {
			return opt.Name
		}
	}
	if vk >= 0x30 && vk <= 0x39 {
		return string(rune(vk))
	}
	if vk >= 0x41 && vk <= 0x5A {
		return string(rune(vk))
	}
	if vk >= 0x70 && vk <= 0x87 {
		return fmt.Sprintf("F%d", vk-0x70+1)
	}
	return ""
}

// VirtualKeyFromName maps a key name back to its Windows VK code.
func VirtualKeyFromName(name string) uint32 {
	for _, opt := range HotkeyKeyOptions {
		if strings.EqualFold(opt.Name, name) {
			return opt.VK
		}
	}
	if len(name) == 1 {
		c := strings.ToUpper(name)[0]
		if (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') {
			return uint32(c)
		}
	}
	return 0x70 // fallback F1
}

// FormatHotkeyAccelerator converts HotkeyConfig to a MyGo accelerator string
// accepted by mygo.GlobalShortcut.Register and menu items (e.g. "Ctrl+Shift+F1").
func FormatHotkeyAccelerator(hk HotkeyConfig) string {
	if !hk.Enabled {
		return ""
	}
	key := VirtualKeyName(hk.VirtualKey)
	if key == "" {
		return ""
	}
	var parts []string
	if hk.Modifiers&ModControl != 0 {
		parts = append(parts, "Ctrl")
	}
	if hk.Modifiers&ModAlt != 0 {
		parts = append(parts, "Alt")
	}
	if hk.Modifiers&ModShift != 0 {
		parts = append(parts, "Shift")
	}
	if hk.Modifiers&ModWin != 0 {
		parts = append(parts, "Super")
	}
	if len(parts) == 0 {
		return ""
	}
	parts = append(parts, key)
	return strings.Join(parts, "+")
}

// FormatAutoSummary returns a compact status bar summary of active auto-clean triggers.
func FormatAutoSummary(auto AutoCleanConfig, lang Language) string {
	return FormatAutoStatusSummary(auto, AutoCleanStatus{}, lang)
}

// FormatAutoStatusSummary combines configured auto-clean rules with live pause / DND state.
func FormatAutoStatusSummary(auto AutoCleanConfig, status AutoCleanStatus, lang Language) string {
	tr := StringsFor(lang)
	if !auto.ThresholdEnabled && !auto.IntervalEnabled {
		return tr.AutoOff
	}
	if status.PermissionPaused {
		return tr.AutoPermPausedBadge
	}
	if status.FullscreenSuppressed {
		return tr.AutoFullscreenBadge
	}
	if !status.PausedUntil.IsZero() && status.PausedUntil.After(time.Now()) {
		return fmt.Sprintf(tr.AutoPausedBadge, status.PausedUntil.Local().Format("15:04"))
	}
	var parts []string
	if auto.ThresholdEnabled {
		parts = append(parts, fmt.Sprintf("≥%d%%", auto.ThresholdPercent))
	}
	if auto.IntervalEnabled {
		parts = append(parts, fmt.Sprintf("%dm", auto.IntervalMinutes))
	}
	return tr.AutoPrefix + " " + strings.Join(parts, " · ")
}

// EffectiveWorkingSet extracts current/peak system working set bytes from a snapshot.
func EffectiveWorkingSet(snap MemorySnapshot) WorkingSetStats {
	ws := snap.SystemWorkingSet
	if ws.CurrentBytes == 0 && ws.PeakBytes == 0 {
		ws.CurrentBytes = snap.SystemCache.Used
		ws.PeakBytes = snap.SystemCache.Total
	}
	return ws
}

// FormatTrayTooltip renders the multi-line Windows tray hover tooltip.
func FormatTrayTooltip(snap MemorySnapshot, lang Language) string {
	tr := StringsFor(lang)
	ws := EffectiveWorkingSet(snap)
	return fmt.Sprintf(
		"MemClean\n%s: %s (%s / %s)\n%s: %s (%s / %s)\n%s: %s (%s %s)",
		tr.PhysicalShort, FormatPercent(snap.Physical.Percent), FormatBytes(snap.Physical.Used), FormatBytes(snap.Physical.Total),
		tr.PageFileShort, FormatPercent(snap.PageFile.Percent), FormatBytes(snap.PageFile.Used), FormatBytes(snap.PageFile.Total),
		tr.SystemWSShort, FormatBytes(ws.CurrentBytes), tr.LabelPeak, FormatBytes(ws.PeakBytes),
	)
}

// RegionShortList returns a compact, localized list of up to maxNames region names.
func RegionShortList(mask RegionMask, lang Language, maxNames int) string {
	if mask == 0 {
		return ""
	}
	if maxNames <= 0 {
		maxNames = 2
	}
	tr := StringsFor(lang)
	var names []string
	for _, r := range AllRegions {
		if !mask.Has(r.Mask) {
			continue
		}
		name := tr.RegionNames[r.Mask]
		// Strip trailing parenthetical English name in zh-CN for compact banners.
		if lang == LangZhCN {
			if idx := strings.Index(name, " ("); idx > 0 {
				name = name[:idx]
			}
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return ""
	}
	sep := ", "
	if lang == LangZhCN {
		sep = "、"
	}
	if len(names) <= maxNames {
		return strings.Join(names, sep)
	}
	suffix := "…"
	if lang == LangZhCN {
		suffix = "等"
	}
	return strings.Join(names[:maxNames], sep) + suffix
}

// IsPermissionErrorText reports whether a raw OS error string represents a privilege/access denial.
func IsPermissionErrorText(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "denied") ||
		strings.Contains(lower, "not all privileges") ||
		strings.Contains(lower, "privilege") ||
		strings.Contains(lower, "permission") ||
		strings.Contains(lower, "elevated")
}

// FormatCleanNotice builds a concise, user-friendly main-window banner notice
// from a CleanResult using the backend's RequiresElevation flag and stable
// permission reason codes (admin_required / privilege_not_held / access_denied).
func FormatCleanNotice(res CleanResult, lang Language) string {
	tr := StringsFor(lang)

	// 1. Elevation needed (admin_required or RequiresElevation).
	adminMask := res.AdminRequiredRegions
	if adminMask == 0 && res.RequiresElevation {
		adminMask = res.DeniedRegions
	}
	if res.RequiresElevation || adminMask != 0 {
		if adminMask != 0 && res.Regions != 0 && adminMask == res.Regions {
			return tr.NoticeAllDenied
		}
		if adminMask != 0 {
			return fmt.Sprintf(tr.NoticePartDenied, adminMask.Count(), RegionShortList(adminMask, lang, 2))
		}
		return tr.NoticeAllDenied
	}

	// 2. Elevated or unknown token missing required OS privilege: do NOT prompt restart loop.
	if res.PrivilegeNotHeldRegions != 0 {
		return fmt.Sprintf(
			tr.NoticePrivNotHeld,
			res.PrivilegeNotHeldRegions.Count(),
			RegionShortList(res.PrivilegeNotHeldRegions, lang, 2),
		)
	}

	// 3. System access denied without missing-elevation signal.
	deniedMask := res.AccessDeniedRegions
	if deniedMask == 0 {
		deniedMask = res.DeniedRegions
	}
	if deniedMask != 0 {
		return fmt.Sprintf(
			tr.NoticeAccessDenied,
			deniedMask.Count(),
			RegionShortList(deniedMask, lang, 2),
		)
	}

	// 4. Unsupported regions on this Windows version.
	if res.UnsupportedRegions != 0 && res.FailedCount == 0 {
		return fmt.Sprintf(tr.NoticeUnsupported, res.UnsupportedRegions.Count())
	}

	// 5. Fallback for other partial errors or warnings.
	if len(res.PartialErrors) > 0 {
		return tr.NoticeCleanPartial
	}
	return ""
}

// FormatUserError translates raw backend/OS errors into concise localized copy.
func FormatUserError(raw string, lang Language) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	tr := StringsFor(lang)
	if IsPermissionErrorText(raw) {
		return tr.NoticePermHint
	}
	return raw
}
