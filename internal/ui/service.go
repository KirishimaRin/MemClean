package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// RegionMask identifies one or more Windows memory regions to clean.
// Bit positions match internal/backend/memory.Region 1:1.
type RegionMask uint32

const (
	RegionWorkingSet             RegionMask = 1 << iota // Process working sets
	RegionSystemFileCache                               // System file cache
	RegionStandbyList                                   // Standby list
	RegionLowPriorityStandbyList                        // Low priority standby list
	RegionModifiedPageList                              // Modified page list
	RegionModifiedFileCache                             // Modified file cache (volume flush)
	RegionRegistryCache                                 // Registry cache
	RegionCombineMemoryLists                            // Combine memory lists (Win10+)

	RegionAll = RegionWorkingSet |
		RegionSystemFileCache |
		RegionStandbyList |
		RegionLowPriorityStandbyList |
		RegionModifiedPageList |
		RegionModifiedFileCache |
		RegionRegistryCache |
		RegionCombineMemoryLists

	RegionRecommended = RegionWorkingSet | RegionSystemFileCache | RegionLowPriorityStandbyList
)

// RegionDescriptor describes one selectable memory cleaning region for menus and settings.
type RegionDescriptor struct {
	Mask            RegionMask
	ID              string
	RequiresAdmin   bool
	CautionNoteKey  string
	DefaultSelected bool
}

// AllRegions lists all 8 Windows memory cleaning regions in display order.
var AllRegions = []RegionDescriptor{
	{Mask: RegionWorkingSet, ID: "working_set", RequiresAdmin: true, DefaultSelected: true},
	{Mask: RegionSystemFileCache, ID: "system_file_cache", RequiresAdmin: true, DefaultSelected: true},
	{Mask: RegionStandbyList, ID: "standby_list", RequiresAdmin: true, CautionNoteKey: "region.note.standby"},
	{Mask: RegionLowPriorityStandbyList, ID: "standby_list_low", RequiresAdmin: true, DefaultSelected: true},
	{Mask: RegionModifiedPageList, ID: "modified_page_list", RequiresAdmin: true, CautionNoteKey: "region.note.modified"},
	{Mask: RegionModifiedFileCache, ID: "modified_file_cache", RequiresAdmin: true},
	{Mask: RegionRegistryCache, ID: "registry_cache", RequiresAdmin: true},
	{Mask: RegionCombineMemoryLists, ID: "combine_memory_lists", RequiresAdmin: true},
}

// Has reports whether all bits in flag are set in m.
func (m RegionMask) Has(flag RegionMask) bool {
	return m&flag == flag && flag != 0
}

// Toggle flips flag in m and returns the updated mask.
func (m RegionMask) Toggle(flag RegionMask) RegionMask {
	return m ^ flag
}

// Count returns how many known region bits are selected.
func (m RegionMask) Count() int {
	n := 0
	for _, r := range AllRegions {
		if m.Has(r.Mask) {
			n++
		}
	}
	return n
}

// MemoryUsage expresses memory capacity in bytes plus percentage [0, 100].
type MemoryUsage struct {
	Total     uint64  `json:"total"`
	Used      uint64  `json:"used"`
	Available uint64  `json:"available"`
	Percent   float64 `json:"percent"`
}

// WorkingSetStats captures the current and peak size of the system file cache
// working set (peak is historical high-water mark, not a fixed capacity limit).
type WorkingSetStats struct {
	CurrentBytes uint64 `json:"currentBytes"`
	PeakBytes    uint64 `json:"peakBytes"`
}

// MemorySnapshot captures all three system memory counters at one point in time.
type MemorySnapshot struct {
	Timestamp        time.Time       `json:"timestamp"`
	Physical         MemoryUsage     `json:"physical"`
	PageFile         MemoryUsage     `json:"pageFile"`
	SystemWorkingSet WorkingSetStats `json:"systemWorkingSet"`
	SystemCache      MemoryUsage     `json:"systemCache"` // Legacy mirror (Used=Current, Total=Peak)
}

// CleanOutcome constants mirror service.Outcome* for consistent outcome-based UI handling.
const (
	OutcomeSucceeded = "succeeded"
	OutcomePartial   = "partial"
	OutcomeDenied    = "denied"
	OutcomeFailed    = "failed"
)

// AutoCleanStatus reports live backend scheduler pause and Do-Not-Disturb state.
type AutoCleanStatus struct {
	PausedUntil          time.Time `json:"pausedUntil"`
	PermissionPaused     bool      `json:"permissionPaused"`
	FullscreenSuppressed bool      `json:"fullscreenSuppressed"`
}

// RecoveryNotice reports an automatic startup recovery of a damaged config or history file.
type RecoveryNotice struct {
	File       string `json:"file"`
	BackupPath string `json:"backupPath"`
	Warning    string `json:"warning,omitempty"`
}

// ProcessMemory describes one high-memory process returned by on-demand TopProcesses.
type ProcessMemory struct {
	PID             uint32 `json:"pid"`
	Name            string `json:"name"`
	WorkingSetBytes uint64 `json:"workingSetBytes"`
	PrivateBytes    uint64 `json:"privateBytes"`
}

// CleanSource identifies what triggered a cleaning pass.
type CleanSource string

const (
	CleanSourceManual    CleanSource = "manual"
	CleanSourceTray      CleanSource = "tray"
	CleanSourceHotkey    CleanSource = "hotkey"
	CleanSourceThreshold CleanSource = "threshold"
	CleanSourceInterval  CleanSource = "interval"
)

// CleanRequest specifies the regions and origin of a cleaning pass.
type CleanRequest struct {
	Regions RegionMask  `json:"regions"`
	Source  CleanSource `json:"source"`
}

// ErrElevationCanceled indicates the user dismissed the Windows UAC prompt.
var ErrElevationCanceled = errors.New("elevation canceled by user")

// ErrAlreadyElevated indicates the process already runs with Administrator privileges.
var ErrAlreadyElevated = errors.New("process is already elevated")

// ErrStartupHintWrite indicates Windows accepted the startup task change,
// but syncing the local skip-uac.json marker failed.
var ErrStartupHintWrite = errors.New("task saved but local startup preference failed to save")

// ErrTaskMismatch indicates the registered Windows scheduled task no longer
// matches this MemClean executable path or SHA-256 digest.
var ErrTaskMismatch = errors.New("registered startup task does not match this MemClean installation")

// CleanResult reports the outcome of a cleaning pass.
type CleanResult struct {
	Outcome                 string         `json:"outcome,omitempty"`
	Timestamp               time.Time      `json:"timestamp"`
	Source                  CleanSource    `json:"source"`
	Regions                 RegionMask     `json:"regions"`
	RequiresElevation       bool           `json:"requiresElevation,omitempty"`
	DeniedRegions           RegionMask     `json:"deniedRegions,omitempty"`
	AdminRequiredRegions    RegionMask     `json:"adminRequiredRegions,omitempty"`
	PrivilegeNotHeldRegions RegionMask     `json:"privilegeNotHeldRegions,omitempty"`
	AccessDeniedRegions     RegionMask     `json:"accessDeniedRegions,omitempty"`
	UnsupportedRegions      RegionMask     `json:"unsupportedRegions,omitempty"`
	FailedCount             int            `json:"failedCount,omitempty"`
	Before                  MemorySnapshot `json:"before"`
	After                   MemorySnapshot `json:"after"`
	ReleasedBytes           uint64         `json:"releasedBytes"`
	ComparisonUnavailable   bool           `json:"comparisonUnavailable,omitempty"`
	Duration                time.Duration  `json:"duration"`
	PartialErrors           []string       `json:"partialErrors,omitempty"`
}

// CleanLogEntry records one historical cleaning event.
type CleanLogEntry struct {
	ID            int64       `json:"id"`
	Outcome       string      `json:"outcome,omitempty"`
	Timestamp     time.Time   `json:"timestamp"`
	Source        CleanSource `json:"source"`
	Regions       RegionMask  `json:"regions"`
	BeforePercent float64     `json:"beforePercent"`
	AfterPercent  float64     `json:"afterPercent"`
	ReleasedBytes uint64      `json:"releasedBytes"`
	Success       bool        `json:"success"`
	Message       string      `json:"message,omitempty"`
}

// PrivilegeStatus reports the current Windows process privilege context.
type PrivilegeStatus struct {
	IsAdmin             bool   `json:"isAdmin"`
	CanElevate          bool   `json:"canElevate"`
	StartupTaskActive   bool   `json:"startupTaskActive"`
	MissingPrivileges   []string `json:"missingPrivileges,omitempty"`
	ProcessIntegrity    string `json:"processIntegrity,omitempty"`
}

// ThemeMode selects light, dark, or OS-tracked appearance.
type ThemeMode string

const (
	ThemeSystem ThemeMode = "system"
	ThemeLight  ThemeMode = "light"
	ThemeDark   ThemeMode = "dark"
)

// Language selects the UI display language.
type Language string

const (
	LangEnUS Language = "en-US"
	LangZhCN Language = "zh-CN"
)

// TrayAction defines what happens on tray icon mouse interactions.
type TrayAction string

const (
	TrayActionNone       TrayAction = "none"
	TrayActionToggleMain TrayAction = "toggle_main"
	TrayActionCleanNow   TrayAction = "clean_now"
	TrayActionSettings   TrayAction = "open_settings"
	TrayActionLogs       TrayAction = "open_logs"
)

// TrayFontStyle selects the rasterized glyph style for the numeric tray icon.
type TrayFontStyle string

const (
	TrayFontBoldSans    TrayFontStyle = "bold_sans"
	TrayFontCompactMono TrayFontStyle = "compact_mono"
	TrayFontClassic     TrayFontStyle = "classic"
)

// HotkeyModifier bitmask matching Windows RegisterHotKey MOD_* bits 0..3.
const (
	ModAlt     uint32 = 1 << 0
	ModControl uint32 = 1 << 1
	ModShift   uint32 = 1 << 2
	ModWin     uint32 = 1 << 3
)

// HotkeyConfig describes the global clean hotkey.
type HotkeyConfig struct {
	Enabled    bool   `json:"enabled"`
	Modifiers  uint32 `json:"modifiers"`  // ModAlt | ModControl | ModShift | ModWin
	VirtualKey uint32 `json:"virtualKey"` // Windows VK_* code (e.g. 0x70 = F1)
}

// AutoCleanConfig configures threshold, interval, and fullscreen Do-Not-Disturb rules.
type AutoCleanConfig struct {
	PauseOnFullscreen bool `json:"pauseOnFullscreen"`
	ThresholdEnabled  bool `json:"thresholdEnabled"`
	ThresholdPercent  int  `json:"thresholdPercent"`
	IntervalEnabled   bool `json:"intervalEnabled"`
	IntervalMinutes   int  `json:"intervalMinutes"`
	CooldownSeconds   int  `json:"cooldownSeconds"`
}

// GeneralConfig covers startup, window behavior, theme, and language.
type GeneralConfig struct {
	LoadOnStartup     bool      `json:"loadOnStartup"`
	SkipUAC           bool      `json:"skipUac"`
	StartMinimized    bool      `json:"startMinimized"`
	CloseToTray       bool      `json:"closeToTray"`
	TrayFreeGPUOnHide bool      `json:"trayFreeGpuOnHide"`
	AlwaysOnTop       bool      `json:"alwaysOnTop"`
	SingleInstance    bool      `json:"singleInstance"`
	Theme             ThemeMode `json:"theme"`
	Language          Language  `json:"language"`
}

// TrayStyleConfig controls dynamic tray icon rendering and mouse actions.
type TrayStyleConfig struct {
	ShowPercent       bool          `json:"showPercent"`
	UseColors         bool          `json:"useColors"`
	TextColor         string        `json:"textColor"`       // #RRGGBB; empty means auto contrast
	BackgroundColor   string        `json:"backgroundColor"` // #RRGGBB; used when !TransparentBg
	NormalColor       string        `json:"normalColor"`
	WarningColor      string        `json:"warningColor"`
	DangerColor       string        `json:"dangerColor"`
	TransparentBg     bool          `json:"transparentBg"`
	RoundedCorners    bool          `json:"roundedCorners"`
	CornerRadius      int           `json:"cornerRadius"` // 0..12 in 32px icon space
	ShowBorder        bool          `json:"showBorder"`
	FontStyle         TrayFontStyle `json:"fontStyle"`
	RefreshIntervalMs int           `json:"refreshIntervalMs"`
	LeftClickAction   TrayAction    `json:"leftClickAction"`
	DoubleClickAction TrayAction    `json:"doubleClickAction"`
	MiddleClickAction TrayAction    `json:"middleClickAction"`
}

// Settings holds the full frontend + backend user configuration.
type Settings struct {
	General        GeneralConfig   `json:"general"`
	Regions        RegionMask      `json:"regions"`
	Auto           AutoCleanConfig `json:"auto"`
	Hotkey         HotkeyConfig    `json:"hotkey"`
	ConfirmClean   bool            `json:"confirmClean"`
	Notifications  bool            `json:"notifications"`
	Logging        bool            `json:"logging"`
	WarningPercent int             `json:"warningPercent"`
	DangerPercent  int             `json:"dangerPercent"`
	Tray           TrayStyleConfig `json:"tray"`
}

// DefaultSettings returns MemClean's recommended default settings.
func DefaultSettings() Settings {
	return Settings{
		General: GeneralConfig{
			LoadOnStartup:     false,
			SkipUAC:           false,
			StartMinimized:    false,
			CloseToTray:       true,
			TrayFreeGPUOnHide: false,
			AlwaysOnTop:       false,
			SingleInstance:    true,
			Theme:             ThemeSystem,
			Language:          LangZhCN,
		},
		Regions: RegionRecommended,
		Auto: AutoCleanConfig{
			PauseOnFullscreen: true,
			ThresholdEnabled:  false,
			ThresholdPercent:  80,
			IntervalEnabled:   false,
			IntervalMinutes:   30,
			CooldownSeconds:   60,
		},
		Hotkey: HotkeyConfig{
			Enabled:    true,
			Modifiers:  ModControl,
			VirtualKey: 0x70, // F1
		},
		ConfirmClean:   true,
		Notifications:  true,
		Logging:        true,
		WarningPercent: 75,
		DangerPercent:  90,
		Tray: TrayStyleConfig{
			ShowPercent:       true,
			UseColors:         true,
			TextColor:         "#FFFFFF",
			BackgroundColor:   "#1F2937",
			NormalColor:       "#2F855A",
			WarningColor:      "#D97706",
			DangerColor:       "#DC2626",
			TransparentBg:     true,
			RoundedCorners:    true,
			CornerRadius:      6,
			ShowBorder:        false,
			FontStyle:         TrayFontBoldSans,
			RefreshIntervalMs: 1000,
			LeftClickAction:   TrayActionToggleMain,
			DoubleClickAction: TrayActionCleanNow,
			MiddleClickAction: TrayActionCleanNow,
		},
	}
}

// Validate checks all settings constraints and returns a human-readable error if invalid.
func (s Settings) Validate() error {
	if s.Regions == 0 || s.Regions&^RegionAll != 0 {
		return errors.New("at least one valid memory cleaning region must be selected")
	}
	if s.Auto.ThresholdPercent < 1 || s.Auto.ThresholdPercent > 100 {
		return errors.New("auto-clean threshold must be between 1 and 100%")
	}
	if s.Auto.IntervalMinutes < 1 || s.Auto.IntervalMinutes > 1440 {
		return errors.New("auto-clean interval must be between 1 and 1440 minutes")
	}
	if s.Auto.CooldownSeconds < 1 || s.Auto.CooldownSeconds > 3600 {
		return errors.New("cooldown must be between 1 and 3600 seconds")
	}
	if s.WarningPercent < 1 || s.DangerPercent > 100 || s.WarningPercent >= s.DangerPercent {
		return errors.New("thresholds must satisfy 1 <= warning < danger <= 100")
	}
	if s.Tray.RefreshIntervalMs < 250 || s.Tray.RefreshIntervalMs > 10000 {
		return errors.New("refresh interval must be between 250 and 10000 ms")
	}
	if s.Tray.CornerRadius < 0 || s.Tray.CornerRadius > 14 {
		return errors.New("tray corner radius must be between 0 and 14")
	}
	if s.Hotkey.Enabled {
		if s.Hotkey.Modifiers == 0 || s.Hotkey.Modifiers > 15 {
			return errors.New("hotkey requires at least one modifier (Ctrl/Alt/Shift/Win)")
		}
		if s.Hotkey.VirtualKey == 0 || s.Hotkey.VirtualKey > 254 {
			return errors.New("hotkey requires a valid key")
		}
	}
	for name, hex := range map[string]string{
		"textColor":       s.Tray.TextColor,
		"backgroundColor": s.Tray.BackgroundColor,
		"normalColor":     s.Tray.NormalColor,
		"warningColor":    s.Tray.WarningColor,
		"dangerColor":     s.Tray.DangerColor,
	} {
		if name == "textColor" && strings.TrimSpace(hex) == "" {
			continue
		}
		if !IsValidHexColor(hex) {
			return fmt.Errorf("%s must use #RRGGBB format (got %q)", name, hex)
		}
	}
	return nil
}

// StartupOptions mirrors Windows Task Scheduler startup & Skip-UAC state.
type StartupOptions struct {
	AutoStart bool `json:"autoStart"`
	SkipUAC   bool `json:"skipUac"`
}

// StartupLoadState tracks asynchronous startup-task query progress in the UI.
type StartupLoadState int

const (
	StartupLoadIdle StartupLoadState = iota
	StartupLoadLoading
	StartupLoadReady
	StartupLoadError
)

// BackendService decouples the frontend UI from internal/backend.
// Phase 2 wires a thin adapter in cmd/memclean implementing this interface.
type BackendService interface {
	GetMemorySnapshot(ctx context.Context) (MemorySnapshot, error)
	CleanMemory(ctx context.Context, req CleanRequest) (CleanResult, error)
	LoadSettings(ctx context.Context) (Settings, error)
	SaveSettings(ctx context.Context, cfg Settings) error
	ResetSettings(ctx context.Context) (Settings, error)
	GetPrivilegeStatus(ctx context.Context) PrivilegeStatus
	RequestElevation(ctx context.Context) error
	GetStartupOptions(ctx context.Context) (StartupOptions, error)
	RefreshStartupOptions(ctx context.Context) (StartupOptions, error)
	SetStartupEnabled(ctx context.Context, enabled bool, skipUAC bool) error
	GetLogs(ctx context.Context, limit int) ([]CleanLogEntry, error)
	ClearLogs(ctx context.Context) error
	AutoCleanStatus() AutoCleanStatus
	PauseAutoClean(minutes int) error
	ResumeAutoClean() error
	RecoveryNotices() []RecoveryNotice
	DataDir() string
	TopProcesses(ctx context.Context, limit int) ([]ProcessMemory, error)
}
