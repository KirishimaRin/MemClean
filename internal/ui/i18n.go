package ui

// Strings holds all localized UI copy for MemClean.
type Strings struct {
	AppName string

	// Menus
	MenuFile          string
	MenuCleanNow      string
	MenuLogs          string
	MenuExit          string
	MenuSettings      string
	MenuPreferences   string
	MenuAlwaysOnTop   string
	MenuStartup       string
	MenuSkipUAC       string
	MenuView          string
	MenuRefresh       string
	MenuTheme         string
	MenuThemeSystem   string
	MenuThemeLight    string
	MenuThemeDark     string
	MenuLanguage      string
	MenuHelp          string
	MenuPrivilege     string
	MenuAbout         string
	MenuShowHide      string
	MenuCleanRegions  string
	MenuAutoClean     string
	MenuPause15m      string
	MenuPause1h       string
	MenuResumeAuto    string

	// Main Window
	PhysicalMemory         string
	PageFile               string
	SystemWorkingSet       string
	PhysicalShort          string
	PageFileShort          string
	SystemWSShort          string
	LabelUsed              string
	LabelFree              string
	LabelTotal             string
	LabelCurrent           string
	LabelPeak              string
	BtnCleanMemory         string
	BtnCleaning            string
	BtnSettings            string
	BtnLogs                string
	BtnElevateNow          string
	StatusReady            string
	StatusLastCleaned      string
	StatusNoComparison     string
	StatusCleanDenied      string
	StatusCleanFailed      string
	BadgeAdmin             string
	BadgeStandard          string
	AutoOff                string
	AutoPrefix             string
	AutoPausedBadge        string
	AutoFullscreenBadge    string
	AutoPermPausedBadge    string
	AutoPermPausedAdmin    string
	AutoPermPausedToken    string
	AdminBannerTitle       string
	AdminBannerDesc        string
	MismatchBannerTitle    string
	MismatchBannerDesc     string
	RecoveryBannerTitle    string
	RecoveryBannerBackup   string
	RecoveryBannerReadOnly string
	BtnOpenDataDir         string
	BtnDismiss             string
	TopProcTitle           string
	TopProcLoading         string
	TopProcEmpty           string
	TrayInitFailed         string

	// Settings Page
	SettingsTitle        string
	BtnBack              string
	TabGeneral           string
	TabMemory            string
	TabAppearance        string
	StartupLoading           string
	StartupLoadFailed        string
	StartupHintWriteErr      string
	StartupTaskMismatchAdmin string
	StartupTaskMismatchUser  string
	BtnRetry                 string
	BtnRebindTask            string
	BtnRemoveOldTask         string
	UnsavedBadge             string
	SectionStartup           string
	SectionWindow            string
	SectionPrivilege         string
	OptLoadOnStartup         string
	OptSkipUAC               string
	OptSkipUACNote           string
	OptStartMinimized        string
	OptCloseToTray           string
	OptTrayFreeGPU           string
	OptAlwaysOnTop           string
	OptSingleInstance    string
	OptTheme             string
	OptLanguage          string
	PrivAdminDetail      string
	PrivStandardDetail   string
	SectionRegions       string
	BtnSelectRecommended string
	BtnSelectAll         string
	SectionAutoClean     string
	OptAutoThreshold       string
	OptAutoInterval        string
	OptCooldownSec         string
	OptPauseOnFullscreen   string
	UnitPercent          string
	UnitMinutes          string
	UnitSeconds          string
	UnitMillis           string
	UnitPixels           string
	SectionHotkey          string
	OptEnableHotkey        string
	OptHotkeyKey           string
	HotkeyStatusRegistered string
	HotkeyStatusConflict   string
	HotkeyConflictHint     string
	BtnRecordHotkey        string
	BtnRecordingHotkey     string
	BtnClearHotkey         string
	HotkeyUnset            string
	OptConfirmBefore       string
	SectionTrayPreview   string
	PreviewDarkBar       string
	PreviewLightBar      string
	SectionThresholds    string
	OptWarningPercent    string
	OptDangerPercent     string
	SectionColors        string
	OptUseTrayColors     string
	OptTextColor         string
	OptBgColor           string
	OptNormalColor       string
	OptWarningColor      string
	OptDangerColor       string
	SectionTrayStyle     string
	OptTransparentBg     string
	OptRoundedCorners    string
	OptCornerRadius      string
	OptShowBorder        string
	OptFontStyle         string
	SectionBehavior      string
	OptRefreshMs         string
	OptShowNotif         string
	OptLeftClick         string
	OptDoubleClick       string
	OptMiddleClick       string
	BtnResetDefaults     string
	BtnCancel            string
	BtnSave              string
	BtnApply             string
	BtnOK                string
	SavedToast           string

	// Region names & notes
	RegionNames map[RegionMask]string
	RegionNotes map[RegionMask]string

	// Tray actions & fonts
	TrayActionLabels map[TrayAction]string
	FontStyleLabels  map[TrayFontStyle]string

	// Dialogs & Notifications
	ConfirmTitle       string
	ConfirmMessage     string
	ConfirmDontAsk     string
	ConfirmProceed     string
	NotifCleanedTitle     string
	NotifCleanedBody      string
	NotifNoReleaseBody    string
	NotifPartialTitle     string
	NotifPartialBody      string
	LogsTitle             string
	LogsEmpty             string
	LogsSummary           string
	BtnClearLogs          string
	BtnCopyLogs           string
	BtnExportLogs         string
	CopiedToast           string
	ExportedToast         string
	ClearLogsConfirmTitle string
	ClearLogsConfirmBody  string
	AboutTitle         string
	AboutDesc          string
	AboutStack         string
	ElevateTitle       string
	ElevateBody        string
	ElevateSuccess     string
	ElevateFailed      string
	NoticeAllDenied       string
	NoticePartDenied      string
	NoticePrivNotHeld     string
	NoticeAccessDenied    string
	NoticeUnsupported     string
	NoticeCleanPartial    string
	NoticePermHint        string
	SourceLabels          map[CleanSource]string
}

var enUSStrings = Strings{
	AppName: "MemClean",

	MenuFile:         "File",
	MenuCleanNow:     "Clean memory",
	MenuLogs:         "Cleaning log…",
	MenuExit:         "Exit",
	MenuSettings:     "Settings",
	MenuPreferences:  "Preferences…",
	MenuAlwaysOnTop:  "Always on top",
	MenuStartup:      "Load on system startup",
	MenuSkipUAC:      "Skip UAC prompt",
	MenuView:         "View",
	MenuRefresh:      "Refresh now",
	MenuTheme:        "Theme",
	MenuThemeSystem:  "System",
	MenuThemeLight:   "Light",
	MenuThemeDark:    "Dark",
	MenuLanguage:     "Language",
	MenuHelp:         "Help",
	MenuPrivilege:    "Privilege status…",
	MenuAbout:        "About MemClean…",
	MenuShowHide:     "Show / Hide Window",
	MenuCleanRegions: "Cleaning areas",
	MenuAutoClean:    "Auto-clean enabled",
	MenuPause15m:     "Pause auto-clean (15 min)",
	MenuPause1h:      "Pause auto-clean (1 hour)",
	MenuResumeAuto:   "Resume auto-clean",

	PhysicalMemory:         "Physical Memory",
	PageFile:               "Page File",
	SystemWorkingSet:       "System Working Set",
	PhysicalShort:          "Physical",
	PageFileShort:          "Page File",
	SystemWSShort:          "System WS",
	LabelUsed:              "Used",
	LabelFree:              "Free",
	LabelTotal:             "Total",
	LabelCurrent:           "Current",
	LabelPeak:              "Peak",
	BtnCleanMemory:         "Clean memory",
	BtnCleaning:            "Cleaning…",
	BtnSettings:            "Settings",
	BtnLogs:                "Log",
	BtnElevateNow:          "Restart as Admin",
	StatusReady:            "Ready",
	StatusLastCleaned:      "Freed %s · %s",
	StatusNoComparison:     "Cleaned (comparison unavailable) · %s",
	StatusCleanDenied:      "Cleanup denied (permissions required)",
	StatusCleanFailed:      "Cleanup failed",
	BadgeAdmin:             "Admin",
	BadgeStandard:          "Standard",
	AutoOff:                "Auto: Off",
	AutoPrefix:             "Auto:",
	AutoPausedBadge:        "Auto: Paused (%s)",
	AutoFullscreenBadge:    "Auto: DND",
	AutoPermPausedBadge:    "Auto: Paused (Perm)",
	AutoPermPausedAdmin:    "Auto-clean paused after repeated permission denials. Click \"Restart as Admin\" to resume.",
	AutoPermPausedToken:    "Auto-clean paused after repeated permission denials. Check account privileges or policy.",
	AdminBannerTitle:       "Running without Administrator privileges",
	AdminBannerDesc:        "Some kernel memory lists require elevation for full cleanup.",
	MismatchBannerTitle:    "App updated or moved",
	MismatchBannerDesc:     "Click \"Restart as Admin\" and rebind in Settings to restore silent Skip-UAC.",
	RecoveryBannerTitle:    "Recovered damaged data file(s)",
	RecoveryBannerBackup:   "Backed up original and restored safely (%s).",
	RecoveryBannerReadOnly: "%s is damaged and could not be backed up; original kept, writes paused.",
	BtnOpenDataDir:         "Data Folder",
	BtnDismiss:             "Dismiss",
	TopProcTitle:           "Top Memory Processes (Top 5)",
	TopProcLoading:         "Sampling process memory…",
	TopProcEmpty:           "No readable processes found.",
	TrayInitFailed:         "System tray icon could not be created; opened main window instead (%s).",

	SettingsTitle:        "Settings",
	BtnBack:              "Back",
	TabGeneral:           "General",
	TabMemory:            "Memory",
	TabAppearance:        "Appearance",
	StartupLoading:           "Checking Windows Task Scheduler…",
	StartupLoadFailed:        "Could not read startup task status.",
	StartupHintWriteErr:      "Windows task saved, but local Skip-UAC marker failed to sync. Click Save again to retry.",
	StartupTaskMismatchAdmin: "Registered task does not match this EXE version or path. Rebind the current version or remove the old task.",
	StartupTaskMismatchUser:  "Registered task does not match this EXE version or path. Restart as Admin below, then re-authorize.",
	BtnRetry:                 "Retry",
	BtnRebindTask:            "Rebind current",
	BtnRemoveOldTask:         "Remove old task",
	UnsavedBadge:             "Unsaved",
	SectionStartup:           "Startup & Elevation",
	SectionWindow:            "Window & Interface",
	SectionPrivilege:         "Privilege Status",
	OptLoadOnStartup:         "Start automatically at Windows login",
	OptSkipUAC:               "Skip UAC prompt via elevated logon task",
	OptSkipUACNote:           "Works from portable folders; relaunch and logon start elevated without UAC. Re-authorize as Admin after updating or moving the EXE.",
	OptStartMinimized:        "Start minimized to system tray",
	OptCloseToTray:           "Minimize to tray when closing window",
	OptTrayFreeGPU:           "Deep tray memory saver (free window GPU memory 30s after hiding)",
	OptAlwaysOnTop:           "Always on top",
	OptSingleInstance:    "Allow only a single running instance",
	OptTheme:             "Theme",
	OptLanguage:          "Language",
	PrivAdminDetail:      "Administrator token active. All 8 memory cleaning regions are available.",
	PrivStandardDetail:   "Standard user token. Elevate to Administrator to clean kernel standby and working sets.",
	SectionRegions:       "Memory Cleaning Areas",
	BtnSelectRecommended: "Recommended",
	BtnSelectAll:         "Select All",
	SectionAutoClean:     "Automatic Cleaning",
	OptAutoThreshold:       "Clean when physical usage exceeds",
	OptAutoInterval:        "Clean periodically every",
	OptCooldownSec:         "Minimum cooldown between runs",
	OptPauseOnFullscreen:   "Pause auto-clean and notifications during fullscreen apps / games",
	UnitPercent:          "%",
	UnitMinutes:          "min",
	UnitSeconds:          "s",
	UnitMillis:           "ms",
	UnitPixels:           "px",
	SectionHotkey:          "Global Shortcut & Confirmation",
	OptEnableHotkey:        "Enable global clean memory hotkey",
	OptHotkeyKey:           "Key",
	HotkeyStatusRegistered: "Registered",
	HotkeyStatusConflict:   "Conflict",
	HotkeyConflictHint:     "Shortcut registration failed — it may already be in use by another app.",
	BtnRecordHotkey:        "Record shortcut",
	BtnRecordingHotkey:     "Press shortcut… (Esc to cancel)",
	BtnClearHotkey:         "Clear",
	HotkeyUnset:            "None",
	OptConfirmBefore:       "Ask for confirmation before cleaning",
	SectionTrayPreview:   "Live Tray Icon Preview",
	PreviewDarkBar:       "Dark Taskbar",
	PreviewLightBar:      "Light Taskbar",
	SectionThresholds:    "Usage Level Thresholds",
	OptWarningPercent:    "Warning level",
	OptDangerPercent:     "Danger level",
	SectionColors:        "Tray Colors",
	OptUseTrayColors:     "Use threshold colors (Normal / Warning / Danger)",
	OptTextColor:         "Text",
	OptBgColor:           "Background",
	OptNormalColor:       "Normal",
	OptWarningColor:      "Warning",
	OptDangerColor:       "Danger",
	SectionTrayStyle:     "Tray Icon Appearance",
	OptTransparentBg:     "Transparent background",
	OptRoundedCorners:    "Rounded corners",
	OptCornerRadius:      "Corner radius",
	OptShowBorder:        "Draw border outline",
	OptFontStyle:         "Digit style",
	SectionBehavior:      "Refresh, Notifications & Mouse",
	OptRefreshMs:         "Refresh interval",
	OptShowNotif:         "Show notification after memory cleanup",
	OptLeftClick:         "Left click",
	OptDoubleClick:       "Double click",
	OptMiddleClick:       "Middle click",
	BtnResetDefaults:     "Reset",
	BtnCancel:            "Cancel",
	BtnSave:              "Save",
	BtnApply:             "Apply",
	BtnOK:                "OK",
	SavedToast:           "Settings saved",

	RegionNames: map[RegionMask]string{
		RegionWorkingSet:             "Working Set",
		RegionSystemFileCache:        "System File Cache",
		RegionStandbyList:            "Standby List",
		RegionLowPriorityStandbyList: "Standby List (Low Priority)",
		RegionModifiedPageList:       "Modified Page List",
		RegionModifiedFileCache:      "Modified File Cache",
		RegionRegistryCache:          "Registry Cache",
		RegionCombineMemoryLists:     "Combine Memory Lists",
	},
	RegionNotes: map[RegionMask]string{
		RegionStandbyList:      "May briefly increase disk reads while caches warm up.",
		RegionModifiedPageList: "Flushes dirty pages to disk before releasing.",
	},
	TrayActionLabels: map[TrayAction]string{
		TrayActionNone:       "Do nothing",
		TrayActionToggleMain: "Show / Hide window",
		TrayActionCleanNow:   "Clean memory",
		TrayActionSettings:   "Open settings",
		TrayActionLogs:       "Open log",
	},
	FontStyleLabels: map[TrayFontStyle]string{
		TrayFontBoldSans:    "Clean Sans",
		TrayFontCompactMono: "Light Mono",
		TrayFontClassic:     "Classic Geometric",
	},

	ConfirmTitle:       "Clean memory?",
	ConfirmMessage:     "Clean %d selected memory area(s)? Current physical memory usage is %s.",
	ConfirmDontAsk:     "Don't ask again",
	ConfirmProceed:     "Clean now",
	NotifCleanedTitle:     "MemClean — Memory Cleaned",
	NotifCleanedBody:      "Freed %s (Physical: %s → %s)",
	NotifNoReleaseBody:    "Cleanup finished (Physical: %s)",
	NotifPartialTitle:     "MemClean — Partially Cleaned",
	NotifPartialBody:      "Freed %s; some selected areas were skipped or denied.",
	LogsTitle:             "Cleaning Log",
	LogsEmpty:             "No memory cleaning events recorded yet.",
	LogsSummary:           "%d clean(s) · Total freed %s",
	BtnClearLogs:          "Clear",
	BtnCopyLogs:           "Copy",
	BtnExportLogs:         "Export",
	CopiedToast:           "Log copied to clipboard",
	ExportedToast:         "Log exported",
	ClearLogsConfirmTitle: "Clear cleaning history?",
	ClearLogsConfirmBody:  "This permanently removes saved cleaning history and log files. Continue?",
	AboutTitle:         "About MemClean",
	AboutDesc:          "Lightweight Windows memory monitor and cleaner.",
	AboutStack:         "Built with Go + github.com/egoist/mygo Native UI (Direct3D 11, zero CGO).",
	ElevateTitle:       "Administrator Privileges",
	ElevateBody:        "MemClean is currently running as a standard user. Restart with Administrator privileges to unlock all 8 kernel memory cleaning regions?",
	ElevateSuccess:     "Privilege status updated.",
	ElevateFailed:      "Could not restart as Administrator: %s",
	NoticeAllDenied:       "Selected areas require Administrator privileges. Click \"Restart as Admin\" above to elevate.",
	NoticePartDenied:      "%d area(s) require Administrator privileges (%s). Click \"Restart as Admin\" before cleaning.",
	NoticePrivNotHeld:     "Current token lacks required privileges for %d area(s) (%s). Check account permissions or system policy.",
	NoticeAccessDenied:    "System denied access to %d area(s) (%s). Open Log for details.",
	NoticeUnsupported:     "%d area(s) are unsupported on this Windows version and were skipped.",
	NoticeCleanPartial:    "Some memory areas could not be cleaned. Open Log for details.",
	NoticePermHint:        "Administrator privileges required. Click \"Restart as Admin\" above to elevate.",
	SourceLabels: map[CleanSource]string{
		CleanSourceManual:    "Manual",
		CleanSourceTray:      "Tray",
		CleanSourceHotkey:    "Hotkey",
		CleanSourceThreshold: "Auto (Threshold)",
		CleanSourceInterval:  "Auto (Timer)",
	},
}

var zhCNStrings = Strings{
	AppName: "MemClean",

	MenuFile:         "文件(F)",
	MenuCleanNow:     "立即清理内存",
	MenuLogs:         "清理日志…",
	MenuExit:         "退出",
	MenuSettings:     "设置(S)",
	MenuPreferences:  "首选项设置…",
	MenuAlwaysOnTop:  "窗口置顶",
	MenuStartup:      "开机自动启动",
	MenuSkipUAC:      "跳过 UAC 提示",
	MenuView:         "视图(V)",
	MenuRefresh:      "立即刷新",
	MenuTheme:        "外观主题",
	MenuThemeSystem:  "跟随系统",
	MenuThemeLight:   "浅色",
	MenuThemeDark:    "深色",
	MenuLanguage:     "界面语言",
	MenuHelp:         "帮助(H)",
	MenuPrivilege:    "权限状态与提权…",
	MenuAbout:        "关于 MemClean…",
	MenuShowHide:     "显示 / 隐藏主窗口",
	MenuCleanRegions: "清理区域",
	MenuAutoClean:    "自动清理开关",
	MenuPause15m:     "暂停自动清理 15 分钟",
	MenuPause1h:      "暂停自动清理 1 小时",
	MenuResumeAuto:   "恢复自动清理",

	PhysicalMemory:         "物理内存 (Physical Memory)",
	PageFile:               "页面文件 (Page File)",
	SystemWorkingSet:       "系统工作集 (System Working Set)",
	PhysicalShort:          "物理内存",
	PageFileShort:          "页面文件",
	SystemWSShort:          "系统工作集",
	LabelUsed:              "已用",
	LabelFree:              "可用",
	LabelTotal:             "总量",
	LabelCurrent:           "当前",
	LabelPeak:              "历史峰值",
	BtnCleanMemory:         "清理内存 (Clean memory)",
	BtnCleaning:            "正在清理…",
	BtnSettings:            "设置",
	BtnLogs:                "日志",
	BtnElevateNow:          "管理员重启",
	StatusReady:            "就绪",
	StatusLastCleaned:      "上次释放 %s · %s",
	StatusNoComparison:     "已清理（未取得对比）· %s",
	StatusCleanDenied:      "未执行清理（需要权限）",
	StatusCleanFailed:      "清理失败",
	BadgeAdmin:             "管理员",
	BadgeStandard:          "标准用户",
	AutoOff:                "自动: 关",
	AutoPrefix:             "自动:",
	AutoPausedBadge:        "自动: 暂停至 %s",
	AutoFullscreenBadge:    "自动: 免打扰",
	AutoPermPausedBadge:    "自动: 权限暂停",
	AutoPermPausedAdmin:    "自动清理因连续权限不足已暂停，请点击上方「管理员重启」后再恢复。",
	AutoPermPausedToken:    "自动清理因连续权限不足已暂停，请检查当前账户权限或组策略。",
	AdminBannerTitle:       "当前未以管理员权限运行",
	AdminBannerDesc:        "清理系统工作集与备用列表等内核区域需要管理员提权。",
	MismatchBannerTitle:    "检测到程序已更新或移动",
	MismatchBannerDesc:     "请点击「管理员重启」并在设置中重新绑定以恢复免 UAC 自动提权。",
	RecoveryBannerTitle:    "已自动恢复损坏的数据文件",
	RecoveryBannerBackup:   "已备份受损文件并恢复默认状态（%s）。",
	RecoveryBannerReadOnly: "%s 受损且无法备份，原文件已保留，相关写入已暂停。",
	BtnOpenDataDir:         "打开数据目录",
	BtnDismiss:             "忽略",
	TopProcTitle:           "高占用进程 (Top 5)",
	TopProcLoading:         "正在采样进程内存…",
	TopProcEmpty:           "暂无可读取的进程数据",
	TrayInitFailed:         "系统托盘图标创建失败，已自动打开主窗口（%s）。",

	SettingsTitle:        "设置",
	BtnBack:              "返回",
	TabGeneral:           "常规",
	TabMemory:            "内存清理",
	TabAppearance:        "外观与托盘",
	StartupLoading:           "正在查询计划任务状态…",
	StartupLoadFailed:        "查询开机计划任务状态失败",
	StartupHintWriteErr:      "Windows 计划任务已保存，但本地免 UAC 标记未能同步，请再次点击「保存」重试。",
	StartupTaskMismatchAdmin: "已注册的计划任务与当前程序版本或路径不匹配（如更新或移动了程序），可重新绑定当前版本或移除旧任务。",
	StartupTaskMismatchUser:  "已注册的计划任务与当前程序版本或路径不匹配，请先在管理员态下重新勾选保存以重新绑定授权。",
	BtnRetry:                 "重试",
	BtnRebindTask:            "重新绑定当前版本",
	BtnRemoveOldTask:         "移除旧任务",
	UnsavedBadge:             "未保存",
	SectionStartup:           "启动与提权",
	SectionWindow:            "窗口与外观",
	SectionPrivilege:         "当前权限状态",
	OptLoadOnStartup:         "开机自动启动 MemClean",
	OptSkipUAC:               "跳过 UAC 提示（高权限计划任务）",
	OptSkipUACNote:           "支持便携目录；开启后退出重开与开机自启均免 UAC 直接管理员启动，更新或移动程序后需在管理员态重新授权。",
	OptStartMinimized:        "启动时最小化到系统托盘",
	OptCloseToTray:           "关闭窗口时隐藏到系统托盘",
	OptTrayFreeGPU:           "托盘深度省内存（隐藏 30 秒后释放窗口图形内存）",
	OptAlwaysOnTop:           "主窗口始终置顶 (Always on top)",
	OptSingleInstance:    "仅允许运行单个实例",
	OptTheme:             "界面主题",
	OptLanguage:          "界面语言",
	PrivAdminDetail:      "已获得管理员令牌，可完整执行全部 8 项内存区域清理。",
	PrivStandardDetail:   "当前为标准用户权限，建议提权以解锁全部内核内存清理能力。",
	SectionRegions:       "内存清理区域（8 项）",
	BtnSelectRecommended: "推荐预设",
	BtnSelectAll:         "全选",
	SectionAutoClean:     "自动清理规则",
	OptAutoThreshold:       "物理内存高于阈值时自动清理",
	OptAutoInterval:        "每隔指定时间定时自动清理",
	OptCooldownSec:         "两次自动清理最短冷却时间",
	OptPauseOnFullscreen:   "全屏应用 / 游戏运行时暂停自动清理与通知",
	UnitPercent:          "%",
	UnitMinutes:          "分钟",
	UnitSeconds:          "秒",
	UnitMillis:           "ms",
	UnitPixels:           "px",
	SectionHotkey:          "全局热键与确认",
	OptEnableHotkey:        "启用全局清理内存快捷键",
	OptHotkeyKey:           "按键",
	HotkeyStatusRegistered: "已注册",
	HotkeyStatusConflict:   "热键冲突",
	HotkeyConflictHint:     "热键注册失败，可能已被其他程序占用，请录制或更换其他组合键。",
	BtnRecordHotkey:        "点击录制快捷键",
	BtnRecordingHotkey:     "请按下组合键… (Esc 取消)",
	BtnClearHotkey:         "清除热键",
	HotkeyUnset:            "未设置",
	OptConfirmBefore:       "清理内存前弹出确认对话框",
	SectionTrayPreview:   "托盘图标实时预览",
	PreviewDarkBar:       "深色任务栏",
	PreviewLightBar:      "浅色任务栏",
	SectionThresholds:    "状态变色阈值",
	OptWarningPercent:    "警告阈值",
	OptDangerPercent:     "危险阈值",
	SectionColors:        "托盘配色方案",
	OptUseTrayColors:     "按占用率阈值自动变色（正常 / 警告 / 危险）",
	OptTextColor:         "文字色",
	OptBgColor:           "背景色",
	OptNormalColor:       "正常色",
	OptWarningColor:      "警告色",
	OptDangerColor:       "危险色",
	SectionTrayStyle:     "托盘图标样式",
	OptTransparentBg:     "透明背景",
	OptRoundedCorners:    "圆角矩形",
	OptCornerRadius:      "圆角半径",
	OptShowBorder:        "显示边框",
	OptFontStyle:         "数字字体风格",
	SectionBehavior:      "刷新间隔、通知与鼠标快捷行为",
	OptRefreshMs:         "内存刷新间隔",
	OptShowNotif:         "清理完成后显示释放量系统通知",
	OptLeftClick:         "左键单击",
	OptDoubleClick:       "左键双击",
	OptMiddleClick:       "中键单击",
	BtnResetDefaults:     "恢复默认",
	BtnCancel:            "取消",
	BtnSave:              "保存",
	BtnApply:             "应用",
	BtnOK:                "确定",
	SavedToast:           "设置已保存",

	RegionNames: map[RegionMask]string{
		RegionWorkingSet:             "工作集 (Working Set)",
		RegionSystemFileCache:        "系统文件缓存 (System File Cache)",
		RegionStandbyList:            "备用列表 (Standby List)",
		RegionLowPriorityStandbyList: "低优先级备用列表 (Standby List Low Priority)",
		RegionModifiedPageList:       "已修改页面列表 (Modified Page List)",
		RegionModifiedFileCache:      "已修改文件缓存 (Modified File Cache)",
		RegionRegistryCache:          "注册表缓存 (Registry Cache)",
		RegionCombineMemoryLists:     "合并内存列表 (Combine Memory Lists)",
	},
	RegionNotes: map[RegionMask]string{
		RegionStandbyList:      "清理后短时间内可能略微增加磁盘读取。",
		RegionModifiedPageList: "会将脏页回写磁盘后再释放内存。",
	},
	TrayActionLabels: map[TrayAction]string{
		TrayActionNone:       "无动作",
		TrayActionToggleMain: "显示 / 隐藏主窗口",
		TrayActionCleanNow:   "立即清理内存",
		TrayActionSettings:   "打开设置",
		TrayActionLogs:       "打开清理日志",
	},
	FontStyleLabels: map[TrayFontStyle]string{
		TrayFontBoldSans:    "简约无衬线 (Clean Sans)",
		TrayFontCompactMono: "纤细等宽 (Light Mono)",
		TrayFontClassic:     "经典几何 (Classic)",
	},

	ConfirmTitle:       "确认清理内存？",
	ConfirmMessage:     "即将清理已勾选的 %d 项内存区域（当前物理内存占用 %s），是否继续？",
	ConfirmDontAsk:     "不再提示",
	ConfirmProceed:     "立即清理",
	NotifCleanedTitle:     "MemClean — 内存清理完成",
	NotifCleanedBody:      "已释放 %s（物理内存：%s → %s）",
	NotifNoReleaseBody:    "内存清理已完成（当前物理内存：%s）",
	NotifPartialTitle:     "MemClean — 部分区域已清理",
	NotifPartialBody:      "已释放 %s，部分区域因权限或系统限制未执行。",
	LogsTitle:             "内存清理日志",
	LogsEmpty:             "暂无内存清理记录。",
	LogsSummary:           "累计 %d 次清理 · 共释放 %s",
	BtnClearLogs:          "清空日志",
	BtnCopyLogs:           "复制日志",
	BtnExportLogs:         "导出日志",
	CopiedToast:           "已复制日志到剪贴板",
	ExportedToast:         "日志已导出",
	ClearLogsConfirmTitle: "清空历史日志？",
	ClearLogsConfirmBody:  "将永久清空已保存的清理历史与日志文件，是否继续？",
	AboutTitle:         "关于 MemClean",
	AboutDesc:          "轻量级 Windows 原生内存监控与清理工具。",
	AboutStack:         "基于 Go + github.com/egoist/mygo 原生 UI（Direct3D 11，零 CGO）构建。",
	ElevateTitle:       "管理员权限引导",
	ElevateBody:        "MemClean 当前以标准用户权限运行。是否以管理员身份重新启动，以解锁全部 8 项内核内存清理区域？",
	ElevateSuccess:     "权限状态已更新。",
	ElevateFailed:      "无法以管理员身份重启：%s",
	NoticeAllDenied:       "所选清理区域均需要管理员权限，请点击上方「管理员重启」提权后再清理。",
	NoticePartDenied:      "%d 项清理区域需要管理员权限（%s），请点击上方「管理员重启」后再清理。",
	NoticePrivNotHeld:     "%d 项清理区域缺少所需系统特权（%s），请检查当前账户权限或系统组策略。",
	NoticeAccessDenied:    "系统拒绝访问 %d 项清理区域（%s），可打开「日志」查看受影响区域。",
	NoticeUnsupported:     "%d 项清理区域在当前 Windows 版本不受支持，已自动跳过。",
	NoticeCleanPartial:    "部分清理区域未能完成，可点击右上角「日志」查看详情。",
	NoticePermHint:        "需要管理员权限，请点击上方「管理员重启」提权后再试。",
	SourceLabels: map[CleanSource]string{
		CleanSourceManual:    "手动清理",
		CleanSourceTray:      "托盘触发",
		CleanSourceHotkey:    "全局热键",
		CleanSourceThreshold: "阈值自动",
		CleanSourceInterval:  "定时自动",
	},
}

// StringsFor returns the localized string table for lang, defaulting to English.
func StringsFor(lang Language) Strings {
	if lang == LangZhCN {
		return zhCNStrings
	}
	return enUSStrings
}
