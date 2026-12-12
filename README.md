# MemClean

**MemClean** 是一款轻量级纯 Go、零 CGO、基于 [`github.com/egoist/mygo`](https://github.com/egoist/mygo) 原生 GPU（Direct3D 11）自绘 UI 的 Windows 内存清理与监控桌面工具。

---

## 核心特性

### 1. 实时监控与按需进程排查
- **三大系统内存指标**：实时采样并展示 **物理内存 (`Physical Memory`)**、**页面文件 (`Page File`)**（通过 `NtQuerySystemInformation(SystemPageFileInformation)` 读取真实磁盘分页文件用量，含已用 / 可用 / 总量与状态分级进度条）以及 **系统工作集 (`System Working Set`)** 的「当前 / 历史峰值 (`CurrentBytes` / `PeakBytes`)」。
- **按需展开高占用进程 Top 5**：主界面底部提供默认折叠的 **高占用进程 (Top 5)** 抽屉；仅在展开且窗口可见时按每 2 秒节拍调用只读 `TopProcesses(ctx, 5)` 采样工作集占用，折叠或隐藏至托盘时零采样、零后台线程。
- **窗口快捷键**：`F5` 立即刷新、`F2` 或 `Ctrl+,` 打开设置、`Ctrl+L` 打开清理日志、`Esc` 返回监控页（未处于热键录制态时）。

### 2. 8 项 Windows 原生内存清理区域与分级反馈
通过 Win32 / NT 原生 API 执行精细化内存整理，并按 `policy.Visit` 固定顺序先回写脏页再释放缓存与备用页：

| 区域标识 | 界面名称 | 底层机制 / 说明 | 推荐预设 |
| --- | --- | --- | :---: |
| `WorkingSet` | 工作集 (`Working Set`) | `MemoryEmptyWorkingSets`，收缩进程工作集（需 `SeProfileSingleProcessPrivilege`） | ✅ |
| `SystemFileCache` | 系统文件缓存 (`System File Cache`) | `SetSystemFileCacheSize(-1, -1, 0)` 刷新系统文件缓存（需 `SeIncreaseQuotaPrivilege`） | ✅ |
| `StandbyList` | 备用列表 (`Standby List`) | `MemoryPurgeStandbyList`，清空备用页列表（短时间内可能略微增加磁盘读取） | — |
| `LowPriorityStandbyList` | 低优先级备用列表 (`Standby List Low Priority`) | `MemoryPurgeLowPriorityStandbyList`，仅清理低优先级备用页（需 `SeProfileSingleProcessPrivilege`） | ✅ |
| `ModifiedPageList` | 已修改页面列表 (`Modified Page List`) | `MemoryFlushModifiedList`，先将脏页回写磁盘后再释放内存 | — |
| `ModifiedFileCache` | 已修改文件缓存 (`Modified File Cache`) | 枚举本地固定磁盘卷并调用 `FlushFileBuffers` 落盘 | — |
| `RegistryCache` | 注册表缓存 (`Registry Cache`) | `SystemRegistryReconciliationInformation`（Windows 8.1+） | — |
| `CombineMemoryLists` | 合并内存列表 (`Combine Memory Lists`) | `SystemCombinePhysicalMemoryInformation` 合并重复物理内存页（Windows 10+） | — |

- **结果分级反馈与防误导通知**：每次清理生成明确的结果分级 `Outcome`（`succeeded` / `partial` / `denied` / `failed`），权限受限项细分为 `admin_required`、`privilege_not_held` 与 `access_denied`；当全部区域被拒绝或失败时自动抑制「清理完成」通知。

### 3. 自动清理调度与免打扰
- **双触发规则**：支持 **物理内存高于阈值自动清理**（默认 `80%`，支持 `1–100%`，内置 `2%` 滞回防抖避免阈值附近反复触发）与 **定时间隔自动清理**（默认 `30` 分钟，支持 `1–1440` 分钟）。
- **最短冷却保护**：每次手动或自动清理后强制等待最短冷却时间（默认 `60` 秒，后端支持 `1–3600` 秒、UI 调节范围 `5–3600` 秒）。
- **全屏 / 游戏免打扰**：触发自动清理前调用 `SHQueryUserNotificationState` 检测 `BUSY`、`RUNNING_D3D_FULL_SCREEN` 与 `PRESENTATION_MODE`，全屏或演示期间自动跳过自动清理与弹窗通知。
- **托盘快捷暂停与异常自停**：可在托盘右键菜单一键暂停自动清理 **15 分钟** 或 **1 小时**，并支持随时恢复；若连续 2 次自动清理均因权限被拒，将自动进入「权限暂停」状态直至手动清理或提权。

### 4. 便携目录免 UAC 自动静默提权
- 开启 **「跳过 UAC 提示（高权限计划任务）」** 后，MemClean 在管理员审批下将当前可执行文件复制到 `%ProgramFiles%\MemClean\Scheduled\<SID>\<SHA-256>\memclean.exe`（仅管理员与 `SYSTEM` 可写），绑定原路径与文件字节的 SHA-256，并注册当前用户的交互式高权限计划任务 `MemClean.<SID>`（`HighestAvailable`）。
- 后续无论开机自启或从原便携目录直接双击运行，均通过本地受保护命名管道（`\\.\pipe\MemClean.Handoff.<SessionID>.<SID>`）静默交接至高权限实例，无需重复确认 UAC。
- 若便携版 `.exe` 被移动或更新导致 SHA-256 / 路径失配，主界面与设置页会自动显示失配横幅，支持在管理员态下 **一键重新绑定当前版本** 或移除旧任务。

### 5. 原生界面交互与矢量动态托盘
- **Windows 11 一体化沉浸顶栏**：采用 `TitleBarHidden` 与 36 DIP 可拖拽自绘顶栏，集成窗口置顶、清理日志、设置与关于入口。
- **单窗口内嵌设置页**：提供「常规 / 内存清理 / 外观与托盘」三标签页，全部数值项均支持 **滑块 + 数字输入框双向联动**（修改即时校验）。
- **全局热键录制与冲突提示**：默认全局热键为 `Ctrl+F1`，支持点击录制组合键与一键清除，并实时显示「已注册 / 热键冲突」状态徽章。
- **极简 SDF 矢量数字动态托盘图标**：基于连续浮点坐标与超采样签名距离场（SDF）渲染 32px 托盘图标（可选简约无衬线 `bold_sans`、纤细等宽 `compact_mono`、经典几何 `classic` 三种字体或极简进度条），自动适应深浅任务栏并支持预览；支持正常 / 警告（默认 `75%`）/ 危险（默认 `90%`）三段自动变色、透明背景、圆角半径（`0–14 px`）、边框与左右键单击/双击动作自定义。
- **中英文双语与主题**：内置 **简体中文 (`zh-CN`，默认)** 与 **English (`en-US`)**，支持 **跟随系统 / 浅色 / 深色** 主题实时切换。

### 6. 轻量设计、数据自愈与日志轮转
- **无 WebView2 依赖**：编译期剔除 WebView2、资源下载器与 UI 检查器（`mygo_nowebview,mygo_nodownload,mygo_noinspector`），单可执行文件开箱即用。
- **零 D3D11 延迟建窗与失败兜底**：启用「启动时最小化到系统托盘」或开机自启时纯托盘驻留，不创建 Direct3D 11 窗口；若托盘图标初始化失败则自动弹出主窗口防止失联。
- **可选托盘深度省内存**：开启 **「托盘深度省内存（隐藏 30 秒后释放窗口图形内存）」** 后，隐藏窗口超过 30 秒自动销毁窗口并触发 `debug.FreeOSMemory()` 释放 GPU/系统内存，再次唤醒时按原位置重建。
- **配置 / 历史损坏自动隔离恢复**：所有 JSON 文件启用严格解码（`DisallowUnknownFields` + 字段范围校验）；若 `config.json` 或 `history.json` 受损，自动重命名为 `*.corrupt-<timestamp>-<rand>.bak` 隔离备份并恢复默认值，在主界面提示恢复横幅与「打开数据目录」按钮。
- **日志 2 MiB 轮转与物理清空/导出**：`history.json` 保留最近 256 条记录，同步可选追加 `clean.jsonl`（单文件达 `2 MiB` 自动轮转至 `clean.jsonl.1`）；日志弹窗支持累计统计、复制、导出 `.txt`/`.log` 文件及物理清空历史与两代日志文件。

---

## 运行与权限说明

- **运行环境**：Windows 10 / Windows 11（`amd64`）。
- **权限差异**：
  - **标准用户（Medium Integrity）**：可正常运行监控面板、查看高占用进程、修改配置与使用系统托盘，但执行内核内存清理区域会被系统拒绝并提示提权引导。
  - **管理员（High Integrity）**：动态在线程模拟令牌上启用 `SeProfileSingleProcessPrivilege` / `SeIncreaseQuotaPrivilege` 并访问固定磁盘卷，完整解锁全部 8 项内存清理功能。

### 便携目录开启「跳过 UAC」的 3 步使用说明
1. **管理员身份启动**：在主界面横幅点击 **「管理员重启」**（或右键以管理员身份运行 `memclean.exe`），确认一次 UAC 授权。
2. **开启并保存**：点击顶栏设置图标进入 **「常规」** 标签页，勾选 **「跳过 UAC 提示（高权限计划任务）」**（按需勾选「开机自动启动 MemClean」），点击 **「保存」**。程序会自动在 `%ProgramFiles%\MemClean\Scheduled\<SID>\` 建立受 SHA-256 绑定的受保护副本并创建计划任务。
3. **免 UAC 静默运行**：此后直接从原便携目录启动或开机自启，均自动静默切换为管理员权限运行，不再弹出 UAC。（若移动或替换了便携版 `.exe`，按横幅提示点击「管理员重启」并在设置中点击 **「重新绑定当前版本」** 即可。）

> 注意：使用 `-data-dir` 指定非默认数据目录或使用 `-no-single-instance` 时，不会触发计划任务自动静默提权。

---

## 从源码构建与测试

### 前置环境
- **Go**：`1.27.3` 或更高版本（参考 [`go.mod`](go.mod)）
- **平台**：Windows `amd64`
- **可选资源工具**：[`windres`](https://sourceware.org/binutils/)（GNU Binutils，仅在重新生成原生资源时需安装；仓库已预置 [`cmd/memclean/rsrc_windows_amd64.syso`](cmd/memclean/rsrc_windows_amd64.syso)，直接 `go build` 即可自动嵌入图标、清单与版本信息）
- **可选竞态检测工具**：支持 CGO 的 C 编译器（如 MinGW-w64 `gcc`，用于 `go test -race`）

### 1. 重新生成内嵌图标、清单与版本资源（可选）
```powershell
go generate ./cmd/memclean
```
该命令运行 [`cmd/memclean/gen_rsrc.go`](cmd/memclean/gen_rsrc.go)，生成 16/24/32/48/64/128/256px 多尺寸芯片图标、`PerMonitorV2` DPI 清单与 `VERSIONINFO`，并通过 `windres` 输出 [`cmd/memclean/rsrc_windows_amd64.syso`](cmd/memclean/rsrc_windows_amd64.syso)。

### 2. 零 CGO 生产构建
```powershell
$env:CGO_ENABLED = "0"
go build -trimpath `
  -tags mygo_nowebview,mygo_nodownload,mygo_noinspector `
  -ldflags "-s -w -H=windowsgui -X github.com/egoist/mygo.production=1 -X main.version=0.1.0" `
  -o dist/memclean.exe ./cmd/memclean
```
- `-tags mygo_nowebview,mygo_nodownload,mygo_noinspector`：剔除 WebView2、运行时下载器与 UI 检查器模块。
- `-ldflags`：`-s -w` 裁剪符号与调试信息；`-H=windowsgui` 以 GUI 子系统运行不显示控制台窗口；`-X github.com/egoist/mygo.production=1` 启用 MyGo 生产模式；`-X main.version=...` 注入版本号。

### 3. 单元测试与竞态检测
```powershell
# 运行全部单元测试
go test ./...

# 启用 CGO 运行数据竞态检测（需 gcc）
$env:CGO_ENABLED = "1"
go test -race ./...
```

---

## 命令行参数

对照 [`cmd/memclean/main_windows.go`](cmd/memclean/main_windows.go)，支持以下启动参数：

| 参数 | 类型 | 默认值 | 用途说明 |
| --- | --- | --- | --- |
| `-data-dir` | `string` | `""`（默认 `%LOCALAPPDATA%\MemClean`） | 指定配置、历史与日志的存储目录；设置非默认路径时跳过自动计划任务提权 |
| `-no-single-instance` | `bool` | `false` | 跳过单实例互斥锁检查（用于开发隔离多开测试；启用时同时跳过自动提权） |
| `-wait-pid` | `int` | `0` | 等待指定父进程 PID 退出后再申请单实例锁（由 UAC 提权重启流程内部传入，最长等待 15 秒） |
| `-from-scheduled-task` | `bool` | `false` | 标记由 Windows 计划任务启动；交接失败时仅输出 stderr 并静默退出，不弹错误弹窗 |
| `-tray-destroy-delay` | `duration` | `0`（省略时遵循界面设置） | 覆盖托盘模式隐藏主窗口后的 D3D11 窗口销毁延迟（例如 `0s` 禁用销毁，`30s` 启用 30 秒延迟释放） |

---

## 项目结构

```text
memclean/
├── go.mod
├── go.sum
├── README.md
├── cmd/
│   └── memclean/
│       ├── main_windows.go          # 程序入口、命令行参数、提权交接与单实例锁
│       ├── adapter_windows.go       # 前后端服务适配、ui-settings.json 与事件桥接
│       ├── adapter_windows_test.go  # 适配器单元测试
│       ├── gen_rsrc.go              # 多尺寸 SDF 图标、DPI 清单与 VERSIONINFO 生成器
│       └── rsrc_windows_amd64.syso  # 预编译 Windows 原生资源文件
└── internal/
    ├── backend/
    │   ├── memory/                  # 内存计数器采样、8 项原生清理与 Top N 进程采样
    │   ├── policy/                  # 清理区域执行顺序与释放量统计
    │   ├── scheduler/               # 阈值/定时调度引擎、冷却、全屏抑制与暂停状态
    │   ├── service/                 # BackendService 核心门面、分级报告与事件发布
    │   ├── store/                   # config.json / history.json / clean.jsonl 持久化、2 MiB 轮转与自愈
    │   └── system/                  # 线程特权启用、单实例互斥锁、全屏检测与免 UAC 计划任务
    └── ui/
        ├── app.go                   # 单窗口生命周期、托盘常驻、D3D11 延迟释放与全局热键
        ├── main_view.go             # 一体化顶栏、内存仪表盘、Top 5 进程抽屉与模态弹窗
        ├── settings_view.go         # 内嵌三标签页设置、滑块+输入联动、热键录制与托盘预览
        ├── tray.go                  # 系统托盘控制器与点击/菜单分发
        ├── tray_render.go           # SDF 矢量数字动态托盘图标光栅化渲染器
        ├── menus.go                 # 托盘右键动态菜单构建
        ├── dialogs.go               # 原生确认对话框、系统通知与纯文本日志导出
        ├── format.go                # 字节/百分比格式化、热键加速键与分级提示格式化
        ├── i18n.go                  # 简体中文 (zh-CN) 与英文 (en-US) 本地化文案
        ├── icons.go                 # 界面矢量图标
        ├── theme.go                 # 跟随系统 / 浅色 / 深色主题调色板
        ├── state.go                 # 线程安全 StoreState 状态容器
        ├── service.go               # UI 层 BackendService 接口与配置结构定义
        ├── mock_service.go          # UI 独立预览与测试 Mock 实现
        └── ui_test.go               # UI 单元测试
```

---

## 致谢

- 感谢 [`github.com/egoist/mygo`](https://github.com/egoist/mygo)（`v0.10.0`）提供的纯 Go 原生 Direct3D 11 桌面 UI、系统托盘与全局快捷键基础设施。
- 感谢 [`golang.org/x/sys`](https://pkg.go.dev/golang.org/x/sys)（`v0.48.0`）提供的 Windows 系统调用封装支持。

---

## 自动发布 Release

仓库已配置 GitHub Actions CI（[`.github/workflows/ci.yml`](.github/workflows/ci.yml)）与自动发布工作流（[`.github/workflows/release.yml`](.github/workflows/release.yml)）。推送形如 `v0.1.0` 的版本标签（或在 Actions 页面手动触发 `Release` 工作流）后，将自动在 `windows-latest` 上运行全量 `go vet` / `go test`、构建零 CGO 生产可执行文件，并发布包含 `memclean-windows-amd64.exe`、便携压缩包与 `SHA256SUMS.txt` 的 GitHub Release。

---

## 许可证

本项目基于 [MIT License](LICENSE) 开源。
