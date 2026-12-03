# Qin书输入法（QinShu IME）Code Wiki

> 适用版本：桌面端 v2.0.11 / Android v1.1.17  
> 文档基于当前仓库快照生成，覆盖架构、模块职责、关键类型与函数、依赖关系、数据格式、构建运行与测试体系。  
> 阅读建议：先看第 1、2 章建立全局认识，再按需深入第 4 至 8 章。

## 目录

1. [项目概览](#1-项目概览)
2. [整体架构](#2-整体架构)
3. [仓库目录与模块地图](#3-仓库目录与模块地图)
4. [桌面端 Go 核心模块](#4-桌面端-go-核心模块)
5. [TSF 原生前端（C++）](#5-tsf-原生前端c)
6. [词库与数据格式](#6-词库与数据格式)
7. [局域网同步子系统](#7-局域网同步子系统)
8. [Android 端](#8-android-端)
9. [安装、构建与运行](#9-安装构建与运行)
10. [关键机制专题](#10-关键机制专题)
11. [测试体系](#11-测试体系)
12. [维护与扩展指南](#12-维护与扩展指南)
13. [附录](#13-附录)

---

## 1. 项目概览

### 1.1 一句话定位

Qin书输入法是一套面向 Windows 11 的轻量高性能中文输入法，采用 **Win11 原生 TSF COM 前端（C++） + Go 核心引擎 + GDI 高 DPI 悬浮窗** 的混合架构，并额外提供 **Android 原生输入法** 与 **局域网词频同步** 能力。

### 1.2 核心能力

| 能力域 | 说明 |
| --- | --- |
| 五笔 86 | 内置标准 86 版大码表（README 标注 94,049 条），支持一/二/三级简码、四码唯一自动上屏、五码顶字上屏、`z` 键通配反查 |
| 拼音 | 内置十万级简体拼音词库（README 标注 128,548 条），支持全拼、简拼、12 组模糊音、整句动态规划、前缀联想、用户选词调频与自动造词 |
| 混输 | 五笔 + 拼音混输、纯五笔、纯拼音三种模式实时切换 |
| 智能输入 | 自定义短语与 `$year/$month/$day/$weekday` 等动态变量、`rq/sj/xq/fh` 快捷指令、智能邮箱（`zxc@`）与智能网址（`http:`/`www.`）补全 |
| 英文模式 | 高频英文词库前缀补全、大小写保持、拼写换位与邻键纠错 |
| 系统集成 | x64/x86 原生 TSF DLL、命名管道支持 AppContainer/低完整性进程、按键自动拉起后端、绿色便携钩子模式 |
| 界面 | 三套高 DPI 主题（简约白 / 万能蓝 / 深邃暗），可拖拽悬浮状态栏、横/竖候选窗、右键功能菜单 |
| 数据安全 | 个人词频、短语、配置、同步日志独立存放于 `%APPDATA%\QinShu\data`，覆盖升级不丢失 |
| 局域网同步 | Win11 被动服务端 + Android 主动端，每日一次增量同步，HMAC-SHA256 验签，多手机星型汇聚 |
| Android | 26 键 / 九宫格 T9、整句 DP、算式计算、人民币大写、验证码/剪贴板智能提取、Emoji 面板、应用内更新 |

### 1.3 技术栈

| 层 | 技术 |
| --- | --- |
| 桌面核心引擎 | Go 1.22（标准库，零第三方依赖），`syscall` 直接调用 Win32 API |
| 桌面系统前端 | C++17 / MSVC / CMake 3.20+，TSF（Text Services Framework）COM 组件 |
| 桌面界面 | Win32 GDI 双缓冲自绘，Per-Monitor DPI Aware V2 |
| 安装器 | Inno Setup 6（`installer/qinshu.iss`） |
| Android | Kotlin 2.0.21、AGP 8.7.3、minSdk 24 / targetSdk 34，零第三方运行时依赖 |
| Android 词库 | 自定义 `qinshu.qdict` v1 二进制格式，`FileChannel.map(READ_ONLY)` 零解析加载 |
| CI/CD | GitHub Actions（Windows + Ubuntu），自动测试、构建、打包、发布 Releases |

### 1.4 代码规模（当前快照）

| 区域 | 主要语言 | 规模 |
| --- | --- | --- |
| `cmd/` + `internal/` | Go | 约 7,850 行（不含测试；含测试约 9,350 行） |
| `tsf/` | C++ | 约 1,060 行（含头文件） |
| `android/` | Kotlin | 约 6,900 行（不含测试） |
| `data/` | 文本词库 | 约 47.9 万行（`wubi86.txt` 94,051 行、`pinyin.txt` 361,639 行、`english.txt` 23,179 行、`emoji_pinyin.txt` 243 行） |

> 词库行数包含注释与原始多音/重复条目；实际加载时会去重并按权重排序。

### 1.5 快速开始

```powershell
# Windows 桌面端：测试并编译
go test -v ./...
go build -ldflags="-H windowsgui -s -w" -o "Qin书.exe" ./cmd/qinshu

# TSF 后端模式运行（需先注册 QinShuTSF_x64.dll）
.\Qin书.exe --tsf

# 免安装钩子模式体验
.\Qin书.exe
```

```bash
# 命令行体验（无需 Windows）
go run ./cmd/qinshu-cli

# 重新生成 Android 二进制词库并构建 APK
go run ./cmd/dictbuild -data data -out android/app/src/main/assets/qinshu.qdict
cd android && ./gradlew assembleRelease
```

更完整的安装、TSF 注册、CI 与发布流程见[第 9 章](#9-安装构建与运行)。

---

## 2. 整体架构

### 2.1 产品拓扑

```mermaid
flowchart LR
    subgraph Win11["Windows 11 桌面端"]
        APP["任意宿主应用<br/>记事本 / 浏览器 / Office / UWP"]
        TSF["QinShuTSF_x64.dll / x86.dll<br/>TSF COM 前端"]
        PIPE["命名管道<br/>QinShuIME"]
        GO["Qin书.exe<br/>Go 引擎 + GDI 悬浮窗"]
        DATA["内置词库 data/*.txt"]
        USER["用户数据<br/>%APPDATA%/QinShu/data"]
        LAN["局域网同步服务<br/>TCP 47891 / UDP 47890"]
        GH["GitHub Releases"]
    end

    subgraph Phone["Android 手机端"]
        IME["Qin书 Android IME<br/>26键 / 九宫格"]
        QDICT["qinshu.qdict<br/>mmap 只读词库"]
        ADB[("SQLite<br/>用户词库")]
    end

    APP -->|"按键 / 焦点事件"| TSF
    TSF <-->|"K / S / F 文本协议"| PIPE
    PIPE <-->|"按键事件 / 上屏文本"| GO
    GO -->|"加载"| DATA
    GO -->|"读写"| USER
    GO <-->|"HTTP 增量 / UDP 发现"| LAN
    GO -->|"检查更新 / 下载安装包"| GH
    Phone -.->|"同一 Wi-Fi 局域网"| LAN
    IME --> QDICT
    IME --> ADB
```

### 2.2 桌面端分层架构

```mermaid
flowchart TB
    subgraph Front["前端接入层"]
        TSF["TSF COM DLL<br/>text_service.cpp / pipe_client.cpp"]
        HOOK["全局低级键盘钩子<br/>WH_KEYBOARD_LL（便携模式）"]
        PIPE["命名管道服务端<br/>internal/win32/pipe_windows.go"]
    end

    subgraph State["输入状态层"]
        ENG["输入状态机<br/>internal/engine"]
        FUZZY["模糊音与音节切分<br/>internal/fuzzy"]
    end

    subgraph Knowledge["知识与持久化层"]
        DICT["词库与词频<br/>internal/dict"]
        CFG["配置管理<br/>internal/config"]
        SYNC["增量日志与 CRDT 合并<br/>internal/dict/sync_delta.go"]
        LS["局域网同步服务<br/>internal/lansync"]
        UPD["在线更新<br/>internal/updater"]
    end

    subgraph UI["表现与系统层"]
        SHELL["Win32 悬浮窗与菜单<br/>internal/win32/ui_windows.go"]
        WIN["Win32 API 封装<br/>internal/win32/win32_windows.go"]
    end

    TSF --> PIPE
    HOOK --> ENG
    PIPE --> ENG
    ENG --> FUZZY
    ENG --> DICT
    DICT --> SYNC
    ENG --> CFG
    ENG --> SHELL
    SHELL --> WIN
    LS --> DICT
    LS --> SYNC
    SHELL --> UPD
```

### 2.3 双运行模式

| 维度 | TSF 原生模式 | 绿色便携模式 |
| --- | --- | --- |
| 启动参数 | `Qin书.exe --tsf` | `Qin书.exe` |
| 按键来源 | TSF DLL 通过命名管道转发 | Go 侧安装 `WH_KEYBOARD_LL` 全局钩子 |
| 兼容范围 | 传统桌面、浏览器、UWP/AppContainer | 绝大多数传统桌面程序 |
| 上屏方式 | TSF `ITfInsertAtSelection` 原生写入 | `SendInput(KEYEVENTF_UNICODE)` |
| Shift 切换 | TSF 事件 + 只读被动 Shift 观察器兜底 | 全局钩子监听 Shift 单击 |
| 适用场景 | 安装版、系统语言栏 `Win + Space` 切换 | 解压即用、免注册体验 |

### 2.4 进程与线程模型

**桌面端 `Qin书.exe`：**

| 执行单元 | 职责 |
| --- | --- |
| 主线程（`runtime.LockOSThread`） | Win32 窗口创建、消息循环、GDI 绘制、菜单、拖拽 |
| 键盘钩子回调线程（系统投递） | 低级键盘钩子回调，仅做轻量分发，不在钩子内做磁盘 I/O |
| 命名管道 accept 协程 | 持续创建管道实例并并发处理客户端连接 |
| 每连接处理协程 | 读取一行协议、分发按键、写回响应 |
| 上屏队列协程 | `SendUnicodeTextAsync` 串行化 `SendInput`，保证顺序 |
| 配置防抖定时器 | 800ms 后异步落盘 `config.json` |
| 用户词频防抖定时器 | 1200ms 后异步落盘 `user_dict.json` |
| 局域网 HTTP/UDP 协程 | 被动响应手机请求，空闲时阻塞等待 |

**TSF DLL：** 由宿主应用加载，运行在宿主的 TSF 线程；每个线程维护 `thread_local` 的待处理按键缓存，避免同一按键被 `OnTestKeyDown` / `OnKeyDown` 重复处理。

### 2.5 端到端按键数据流

```mermaid
sequenceDiagram
    autonumber
    participant U as 用户
    participant H as 宿主应用
    participant T as TSF DLL
    participant P as 命名管道
    participant G as Go 引擎
    participant W as 悬浮窗
    participant D as 词库

    U->>H: 输入按键
    H->>T: OnTestKeyDown / OnKeyDown
    T->>T: 过滤 Win 键、Alt、Shift 单击
    T->>P: K vk ch ctrl alt shift x y
    P->>G: dispatchPipeLine
    G->>G: Engine.HandleKey 状态机
    G->>D: QueryWubi / QueryPinyin / QueryPhrases
    D-->>G: 候选列表
    G-->>P: E 吞键 或 C 加十六进制上屏文本
    P-->>T: 响应
    T->>H: ITfInsertAtSelection 上屏（仅 C 响应）
    G->>W: PostMessage WM_USER+101 刷新
    W->>W: GetViewState + GDI 双缓冲绘制
    U->>W: 点击候选 / 拖拽状态栏
    W->>G: SelectCandidate / ToggleLanguage
    G-->>W: 上屏文本
```

### 2.6 数据存储布局

| 路径 | 内容 | 是否随升级保留 |
| --- | --- | --- |
| `<安装目录>/data/wubi86.txt` | 内置五笔 86 只读词库 | 安装包覆盖 |
| `<安装目录>/data/pinyin.txt` | 内置拼音只读词库 | 安装包覆盖 |
| `<安装目录>/data/english.txt` | 内置英文词库 | 安装包覆盖 |
| `<安装目录>/data/emoji_pinyin.txt` | 拼音到 Emoji 联想表（Android 编译用） | 安装包覆盖 |
| `%APPDATA%\QinShu\data\config.json` | 配置与 6 位同步配对码 | 保留 |
| `%APPDATA%\QinShu\data\user_dict.json` | 用户动态词频（含 bigram） | 保留 |
| `%APPDATA%\QinShu\data\phrases.txt` | 自定义短语 | 保留 |
| `%APPDATA%\QinShu\data\sync_oplog.jsonl` | 增量同步操作日志 | 保留 |
| `%APPDATA%\QinShu\data\lan_sync_peers.json` | 各手机同步水位线 | 保留 |
| `%APPDATA%\QinShu\data\wubi86_extra.txt` / `pinyin_extra.txt` | 用户导入的扩展词库 | 保留 |
| `%APPDATA%\QinShu\data\portable.flag` | 存在时视为便携模式，优先使用安装目录 `data`（不可写时回退 AppData） | 保留 |

---

## 3. 仓库目录与模块地图

### 3.1 目录结构

```text
qinshu/
├── cmd/
│   ├── qinshu/              # 桌面端主程序（Windows / 非 Windows 占位）
│   ├── qinshu-cli/          # 命令行体验与词库导入工具
│   └── dictbuild/           # Android qdict 二进制词库编译器
├── internal/
│   ├── config/              # 配置模型、主题、目录解析、原子落盘
│   ├── dict/                # 五笔/拼音/英文/短语/词频/整句 DP/导入导出
│   ├── engine/              # 输入法状态机、按键路由、智能邮箱与网址
│   ├── fuzzy/               # 拼音音节表、模糊音展开、音节切分
│   ├── lansync/             # 局域网同步 HTTP + UDP 服务
│   ├── updater/             # GitHub Releases 更新检查与安装包下载
│   └── win32/               # Win32 API 封装、悬浮窗、键盘钩子、命名管道
├── tsf/                     # Windows TSF COM DLL（C++）
├── android/                 # Android 输入法工程（Kotlin）
├── data/                    # 内置文本词库与短语
├── assets/                  # 图标
├── installer/               # Inno Setup 安装脚本
├── .github/workflows/       # Windows / Android 自动构建与发布
└── *.bat                    # 编译、安装、卸载、下载词库脚本
```

### 3.2 模块依赖关系

```mermaid
flowchart LR
    MAIN["cmd/qinshu"] --> CFG["internal/config"]
    MAIN --> DICT["internal/dict"]
    MAIN --> ENG["internal/engine"]
    MAIN --> LAN["internal/lansync"]
    MAIN --> W32["internal/win32"]

    CLI["cmd/qinshu-cli"] --> CFG
    CLI --> DICT
    CLI --> ENG

    ENG --> CFG
    ENG --> DICT
    ENG --> FUZ["internal/fuzzy"]

    DICT --> FUZ
    DICT --> CFG
    LAN --> DICT
    LAN --> CFG
    W32 --> ENG
    W32 --> CFG
    W32 --> UPD["internal/updater"]

    DB["cmd/dictbuild"] --> DATA["data/*.txt"]
    AND["android/app"] --> QDICT["qinshu.qdict"]
    DB --> QDICT
```

**依赖原则：**

- `internal/fuzzy` 为纯算法包，不依赖其他业务包。
- `internal/dict` 依赖 `fuzzy`，是词库与词频的唯一数据源。
- `internal/engine` 依赖 `config`、`dict`、`fuzzy`，不直接依赖 Win32。
- `internal/win32` 是平台外壳，依赖 `engine/config/updater`。
- 所有包均只使用 Go 标准库，无外部模块依赖（`go.mod` 仅声明 `module qinshu` 与 `go 1.22`）。

---

## 4. 桌面端 Go 核心模块

### 4.1 程序入口：`cmd/qinshu`

#### 文件职责

| 文件 | 说明 |
| --- | --- |
| `main_windows.go` | Windows 真正的启动流程 |
| `main_other.go` | 非 Windows 构建占位，仅打印提示 |
| `qinshu.rc` | 图标资源脚本（编译时嵌入 EXE） |

#### 启动流程（[main_windows.go](file:///workspace/cmd/qinshu/main_windows.go)）

1. 解析 `-tsf` 标志，决定是否以 TSF 后端服务模式运行。
2. `debug.SetGCPercent(60)`、`debug.SetMemoryLimit(160 << 20)`，降低十万级词库下的 GC 抖动与内存峰值。
3. `config.BaseDir()` 定位程序根目录；`config.UserDataDir(baseDir)` 定位可写用户目录。
4. `dict.NewWithUserDir(filepath.Join(baseDir, "data"), userDataDir)` 加载内置词库与用户数据。
5. `lansync.Start(cfg, dictionary, userDataDir)` 启动被动同步服务（失败不阻断主流程）。
6. `engine.New(cfg, dictionary, baseDir)` 创建状态机。
7. `win32.RunApp(eng, baseDir, *tsfMode)` 进入 Win32 消息循环，退出时统一刷盘。

#### 关键函数

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `main` | `func main()` | 进程入口，组合配置、词库、同步、引擎与 UI |
| `dict.NewWithUserDir` | `func NewWithUserDir(systemDataDir, userDataDir string) *Dictionary` | 双目录词库构造 |
| `lansync.Start` | `func Start(cfg *config.Config, d *dict.Dictionary, userDataDir string) (*Server, error)` | 启动同步服务 |
| `win32.RunApp` | `func RunApp(eng *engine.Engine, baseDir string, tsfMode bool) error` | Win32 主循环 |

### 4.2 配置模块：`internal/config`

#### 核心类型

**`Config`**（[config.go](file:///workspace/internal/config/config.go#L97-L120)）保存全部可持久化设置：

| 字段 | JSON 键 | 说明 | 默认值 |
| --- | --- | --- | --- |
| `InputMode` | `input_mode` | `mixed` / `wubi` / `pinyin` | `mixed` |
| `Language` | `language` | `zh` / `en` | `zh` |
| `ChinesePunctuation` | `chinese_punctuation` | 中文标点开关 | `true` |
| `FuzzyEnabled` | `fuzzy_enabled` | 模糊音总开关 | `true` |
| `FuzzyRules` | `fuzzy_rules` | 12 组模糊音细项 | 见 `DefaultFuzzyRules` |
| `AutoCommit4thCode` | `auto_commit_4th_code` | 五笔四码唯一自动上屏 | `true` |
| `PushCommit5thCode` | `push_commit_5th_code` | 五笔五码顶字上屏 | `true` |
| `ShowReverseHint` | `show_reverse_hint` | 五笔/拼音反查提示 | `true` |
| `PageSize` | `page_size` | 每页候选数（5–9） | `5` |
| `HorizontalCandidates` | `horizontal_candidates` | 候选窗横向排列 | `true` |
| `SemicolonSelect2nd` | `semicolon_select_2nd` | `;` 选第二候选 | `true` |
| `DynamicFrequency` | `dynamic_frequency` | 动态调频 | `true` |
| `AutoLearnPhrases` | `auto_learn_phrases` | 整句选词自动学习 | `true` |
| `CtrlSpaceToggle` | `ctrl_space_toggle` | Ctrl+Space 切换中英文 | `true` |
| `Theme` | `theme` | `classic_light` / `wanneng_blue` / `dark_slate` | `classic_light` |
| `StatusBarX/Y` | `status_bar_x/y` | 状态栏位置 | 无 |
| `HasSavedStatusPos` | `has_saved_status_pos` | 是否已保存位置 | `false` |
| `LanSyncEnabled` | `lan_sync_enabled` | 局域网同步开关 | `true` |
| `LanSyncPort` | `lan_sync_port` | HTTP 同步端口 | `47891` |
| `LanSyncPin` | `lan_sync_pin` | 6 位配对码 | 随机生成 |

**`Theme`** 定义 GDI 配色（BGR `0x00BBGGRR`）：`Bg/Border/CodeFg/TextFg/IndexFg/HintFg/ActiveBg/ActiveFg/StatusBg/StatusFg/Accent/Divider`。内置三套主题见 [config.go](file:///workspace/internal/config/config.go#L49-L95)。

#### 关键函数

| 函数 | 说明 |
| --- | --- |
| `Default()` | 返回默认配置，首次运行自动生成 6 位配对码 |
| `Clone()` | 深拷贝 `FuzzyRules`，供异步落盘无锁序列化 |
| `ApplySouthPreset()` | 一键启用南方常用模糊音预设 |
| `SetAllFuzzy(bool)` | 全开/全关 12 组模糊音 |
| `CurrentTheme()` | 返回当前主题，非法值回退 `classic_light` |
| `BaseDir()` | 优先可执行文件目录（存在 `data/`），否则当前工作目录 |
| `UserDataDir(baseDir)` | 解析可写用户目录并执行旧数据迁移 |
| `Load(baseDir)` | 读取并校正 `config.json`，缺失字段补默认值 |
| `Save(cfg, baseDir)` | 先写 `.tmp` 再 `os.Rename` 原子落盘 |
| `SaveAsync(cfg, baseDir)` | 800ms 防抖异步落盘 |
| `FlushAsync()` | 立即冲刷待落盘配置 |

#### 用户数据目录决议

```mermaid
flowchart TD
    A["BaseDir()"] --> B{"位于 Program Files / ProgramData<br/>且不存在 portable.flag ?"}
    B -->|是| C["%APPDATA%/QinShu/data<br/>并迁移旧安装目录数据"]
    B -->|否| D{"baseDir/data 可创建且可写?"}
    D -->|是| E["使用 baseDir/data（便携模式）"]
    D -->|否| C
```

迁移文件列表：`config.json`、`user_dict.json`、`phrases.txt`、`sync_oplog.jsonl`、`lan_sync_peers.json`、`wubi86_extra.txt`、`pinyin_extra.txt`。迁移采用“不覆盖已存在文件 + 临时文件重命名”的保守策略。

### 4.3 模糊音与音节切分：`internal/fuzzy`

#### 核心数据

| 名称 | 说明 |
| --- | --- |
| `ValidSyllables` | 全部标准汉语拼音音节集合 |
| `ValidSyllablePrefixes` | 所有合法音节前缀（含 `zhon`、`shur` 等未输完形式） |
| `SyllablesByPrefix` | 前缀 → 匹配的完整音节有序列表，如 `ko` → `kong/kou` |
| `FuzzyInitialPairs` | 7 组声母模糊：`z_zh/c_ch/s_sh/l_n/f_h/r_l/k_g` |
| `FuzzyFinalPairs` | 5 组韵母模糊：`ian_iang/uan_uang/an_ang/en_eng/in_ing` |
| `uvEquiv` | `lu/lv`、`lue/lve`、`nu/nv`、`nue/nve` 双向容错 |

#### 核心函数

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `SplitInitialFinal` | `func SplitInitialFinal(syl string) (string, string)` | 拆分声母/韵母，优先匹配 `zh/ch/sh` |
| `ExpandSyllable` | `func ExpandSyllable(syl string, enabled bool, rules map[string]bool) []QueryVariant` | 展开单音节的模糊音与 u/v 变体，带权重 |
| `SegmentPinyin` | `func SegmentPinyin(raw string, maxPaths int) [][]string` | DFS 将连续拼音串切为多组音节路径 |
| `ExpandQuery` | `func ExpandQuery(raw string, enabled bool, rules map[string]bool, maxVariants int) []QueryVariant` | 多音节串整体模糊展开 |
| `ExpandInitials` | `func ExpandInitials(initials string, enabled bool, rules map[string]bool, maxVariants int) []Variant` | 简拼首字母模糊展开（如 `ln` → `nl/nn/ll`） |
| `IsPotentialPinyinPrefix` | `func IsPotentialPinyinPrefix(raw string) bool` | 判断 4 字母串是否可能是拼音前缀，防止五笔四码误上屏 |

#### 算法要点

- 模糊音权重：声母/韵母变体 `0.96`，简拼首字母变体 `0.85`。设计目的是“开启模糊音即视为读音等价”，排序主要由词频决定，避免高频词被生僻精确字压制。
- `-on → -ong` 容错：输入 `panzhon` 可匹配 `panzhong`，权重 `0.95`。
- 音节切分优先级：完整音节（最长优先）→ 省略 `g` 的 `-on` 形式 → 末尾未完成合法前缀 → `zh/ch/sh` 双字母简拼 → 单字母兜底。
- 多路径惩罚：第 2 条及之后的切分路径乘以 `0.92`，保证更自然的切分优先。

### 4.4 词库模块：`internal/dict`

#### 4.4.1 核心类型

**`Candidate`**（[dict.go](file:///workspace/internal/dict/dict.go#L20-L29)）：

| 字段 | 说明 |
| --- | --- |
| `Text` | 候选词文本 |
| `Code` | 对应编码 |
| `Source` | `wubi` / `pinyin` / `english` / `command` / `phrase` |
| `Score` | 排序分 |
| `Hint` | 反查提示，如 `五:khlg`、`拼:zhong`、`短语`、`整句`、`联想` |
| `Composed` | 是否为整句拼接候选 |
| `Segments` | 整句分段词列表，用于词对学习 |

**`Dictionary`**（[dict.go](file:///workspace/internal/dict/dict.go#L55-L84)）内部结构：

| 字段 | 说明 |
| --- | --- |
| `dataDir` / `userDataDir` | 只读内置词库目录 / 可写用户目录 |
| `wubiMap` / `wubiKeys` | 五笔编码 → 词条；有序键表支持二分前缀查询 |
| `pinyinMap` / `pinyinKeys` | 全拼键（无分隔）→ 词条；有序键表 |
| `pinyinInitialsMap` | 简拼键（首字母串/完整声母串）→ 词条 |
| `englishPrefixMap` | 英文前 1–4 字母 → 词条 |
| `phraseMap` | 自定义短语缩写 → 模板列表 |
| `wordToWubi` / `charToPinyin` | 反查映射 |
| `userFreq` | `source → code → word → bonus`，含 `wubi/pinyin/english/phrase/command/bigram` 六个分区 |
| `syncLogPath` / `syncSeq` / `syncOps` | 局域网增量日志与流水号 |

#### 4.4.2 加载与索引构建

`Reload()`（[dict.go](file:///workspace/internal/dict/dict.go#L166-L240)）执行：

1. 清空全部内存索引。
2. 加载 `data/wubi86.txt` + `userData/wubi86_extra.txt`。
3. 加载 `data/pinyin.txt` + `userData/pinyin_extra.txt`。
4. 加载 `data/english.txt`。
5. 加载 `phrases.txt`、`user_dict.json`、`sync_oplog.jsonl`。
6. 对每个键的词条去重（同词取最高权重）、按权重降序、同权重按词条字典序排序。
7. 构建排序后的 `wubiKeys` / `pinyinKeys`，供 `sort.SearchStrings` 做 O(log N) 前缀扫描。

#### 4.4.3 查询接口与排序策略

| 函数 | 说明 | 关键打分 |
| --- | --- | --- |
| `QueryWubi(code, showHint, limit)` | 五笔精确查询 + 用户补词 + 2/3 码前缀补全 + `z` 通配 | 精确：`weight + userBonus + 1000`；前缀：`weight*0.35 + bonus`；通配：`weight*0.8 + bonus` |
| `QueryPinyin(rawCode, fuzzyEnabled, rules, showHint, limit)` | 全拼/简拼/模糊音/前缀/整句 | 词条：`(weight + bonus + lenBonus) * variantWeight + 800`；简拼：`(weight*0.55 + bonus) * weight`；前缀：`weight*0.32` |
| `QueryEnglish(prefix, limit)` | 英文前缀补全，保持全大写/首字母大写风格 | `weight + bonus + 500`（精确命中） |
| `QueryPhrases(code)` | 自定义短语，展开 `$year` 等变量 | `3500 - i*10 + bonus` |
| `QueryWubi` 反查 | `Hint` 由 `getPinyinHintLocked` 生成 | 单字查 `charToPinyin`；多字按五笔拆分规则生成 |
| `QueryPinyin` 反查 | `Hint` 由 `getWubiHintLocked` 生成 | 单字/词组反查五笔编码 |

拼音候选还会合并：

- 用户词频中该编码下已学词（基准 `1200 + bonus`）。
- 简拼索引候选。
- 前缀联想候选（结果不足 8 条时）。
- 整句 DP 候选（`composeSentencesLocked`，最多插入 3–5 条，`Hint` 为 `整句`/`联想`）。

#### 4.4.4 动态词频与词对学习

| 函数 | 说明 |
| --- | --- |
| `BoostSelection(source, code, word, absIndex, pageSize)` | 按候选位置分档调权：首页首位 `+600`、首页非首位 `+1500`、第 2 页及以上 `+2500` |
| `BoostWordBy(source, code, word, delta)` | 指定增量调权，单条上限 `15000`，异步防抖落盘 |
| `GetUserBonus(source, code, word)` | 读取用户加分 |
| `AddUserWord(source, code, word, weight)` | 手动造词/整句学习，立即写入内存索引并加入用户词频 |
| `RecordBigram(prev, next)` | 记录词对搭配，增量 `1800` |
| `RecordBigrams(segments)` | 对整句分段的所有相邻词对逐条记录 |

**词对（bigram）规则：**

- 仅接受 1–4 个汉字的词条，且前后词总字数 ≥ 3。
- 评分：`2200 + bonus*0.65`，在整句 DP、前缀联想、候选排序中作为额外加分。
- 用户连续在 15 秒内先后上屏两个合法词时，自动记录词对。
- 半截编码/非汉字/超长词不会污染词库。

#### 4.4.5 整句动态规划（Beam DP）

`composeSentencesLocked(syls, fuzzyEnabled, rules, maxResults)`（[dict.go](file:///workspace/internal/dict/dict.go#L1191-L1422)）：

- 支持 2–16 个音节。
- 每个位置保留 Top-5 Beam 节点（`beamK = 5`）。
- 每次转移尝试 1–4 个音节跨度（`span`），跨度奖励：
  - 2 音节：`+4800`
  - 3 音节：`+9500`
  - 4 音节及以上：`+14500`
- 每个跨度内最多扫描 24 条词条，前 4 条必取，之后仅保留用户命中或词对命中的词。
- 对末尾未输完音节使用 `topTrailingPrefixesLocked` 做精确前缀枚举，返回 Top-K 联想。
- 支持“已学词对前缀直达”：如已记录 `盘中 → 监控`，输入 `panzhongj` 可直接补全 `盘中监控`。
- 完整覆盖全部音节时输出 `complete=true`；只能覆盖部分时按 `0.7` 缩放并标记为联想。

#### 4.4.6 词库导入

`ImportFile(kind, srcPath)`（[dict.go](file:///workspace/internal/dict/dict.go#L1719-L1818)）支持：

- Rime YAML 词库（跳过头部直到 `...`）。
- Rime/万能五笔/极点五笔 TXT。
- 自动识别“编码在前”或“词条在前”的列顺序。
- 输出到 `userData/wubi86_extra.txt` 或 `pinyin_extra.txt`，随后 `Reload()` 立即生效。

### 4.5 增量同步存储：`internal/dict/sync_delta.go`

#### `DeltaOp`

| 字段 | 说明 |
| --- | --- |
| `Seq` | 桌面端单调递增流水号 |
| `Kind` | `freq` 或 `phrase` |
| `Source` | `wubi/pinyin/english/phrase/command/bigram` |
| `Code` / `Word` | 编码与词条 |
| `Bonus` | 词频加分 |
| `Pinned` | 是否置顶 |
| `Deleted` | 软删除墓碑 |
| `UpdatedAtMs` | 毫秒时间戳，用于 LWW |

#### 关键函数

| 函数 | 说明 |
| --- | --- |
| `initSyncStoreLocked()` | 启动时加载 `sync_oplog.jsonl` 并恢复最大序号 |
| `appendSyncOpLocked(op)` | 追加操作；超过 6000 条自动压缩并重写日志 |
| `compactOps` | 同一 `kind/source/code/word` 仅保留最后一条 |
| `ExportDelta(sinceSeq, excludeWubi)` | 导出增量；`excludeWubi=true` 时把多字五笔词派生为拼音词频 |
| `ExportFullSnapshot(excludeWubi)` | 导出全量词频与短语，供新手机首次配对 |
| `MergeDelta(ops)` | 合并手机端增量 |
| `SyncSeq()` | 当前流水号 |
| `HasSyncableData()` | 是否已有可同步数据 |
| `wordToFullPinyinLocked(word)` | 2–6 字中文词按单字拼音表派生全拼 |

#### 合并语义（CRDT）

- 词频：`bonus = max(local, remote)`，上限 `15000`。
- 删除：按 `UpdatedAtMs` LWW 写入墓碑。
- **五笔词频保护**：`MergeDelta` 直接忽略 `source == "wubi"` 的操作，避免手机覆盖桌面端五笔习惯。
- 短语：按 `(abbr, content)` 去重并集，删除按 LWW。
- 合并后统一调度词频落盘，短语变更原子重写 `phrases.txt`。

### 4.6 输入状态机：`internal/engine`

#### 核心类型

**`Action`**：`Handled bool`、`CommitText string`、`UpdateUI bool`。  
**`ViewState`**：提供给悬浮窗的只读快照，包含缓冲、页码、总页数、当前页候选、选中项、语言、输入模式、标点/模糊音开关、临时英文、智能模式。

**`Engine`**（[engine.go](file:///workspace/internal/engine/engine.go#L89-L108)）状态字段：

| 字段 | 说明 |
| --- | --- |
| `buffer` | 当前编码缓冲 |
| `candidates` | 全量候选 |
| `page` / `selectedIndex` | 页码与页内选中项 |
| `tempEnglish` | 首字母大写触发的临时英文模式 |
| `smartMode` | `""` / `email` / `url` |
| `doubleQuoteOpen` / `singleQuoteOpen` | 中文引号开合状态 |
| `lastCommittedRune` | 上一个上屏字符，用于数字后保留半角句点 |
| `lastZhWord` / `lastZhTime` | 词对学习上下文 |

#### `HandleKey` 处理顺序

```mermaid
flowchart TD
    A["HandleKey(keyName, ch, ctrl, alt, shift)"] --> B{"Ctrl 组合?"}
    B -->|Ctrl+Space| C["切换中英文"]
    B -->|Ctrl+.| D["切换中英文标点"]
    B -->|Ctrl+Shift+M| E["循环切换输入模式"]
    B -->|Ctrl+Shift+F| F["切换模糊音"]
    B -->|其他 Ctrl| G["未处理，放行"]
    A --> H{"Alt?"}
    H -->|是| G
    A --> I{"英文模式?"}
    I -->|是| J["handleEnglishModeKeyLocked"]
    A --> K{"buffer 非空?"}
    K -->|是| L["BackSpace / Esc / Enter / Space / Tab / 方向键<br/>翻页键 / 数字选词 / ; 与 ' 选词<br/>智能邮箱与网址触发"]
    K -->|否| M["字母键处理"]
    M --> N{"buffer 为空且首字母大写?"}
    N -->|是| O["进入临时英文"]
    N -->|否| P{"纯五笔且已有 4 码?"}
    P -->|是| Q["五码顶字上屏"]
    P -->|否| R["追加编码并刷新候选"]
    R --> S{"满足四码唯一自动上屏?"}
    S -->|是| T["选中首候选并上屏"]
    A --> U["中文标点转换"]
```

#### 自动上屏条件

**四码唯一自动上屏**（`AutoCommit4thCode`）：

- 缓冲长度恰为 4，且不含 `z`。
- 当前候选没有 `phrase` 或 `command` 特殊候选。
- 纯五笔模式：精确五笔候选恰好 1 条。
- 混输模式：精确五笔候选恰好 1 条、精确拼音候选为 0 条，且 `fuzzy.IsPotentialPinyinPrefix(buffer)` 为假（防止截断正在输入的拼音长词）。

**五码顶字上屏**（`PushCommit5thCode`）：

- 纯五笔模式下已有 4 码时再输入字母，先将当前首候选上屏，再以新字母重新开始编码。

#### 选词与学习

`selectCandidateLocked(indexInPage)`：

- 若候选含至少 2 个分段：记录所有相邻词对；整句候选且开启自动学习时，以 `2200` 权重写入用户词频。
- 普通候选：按位置调权；合法中文词在 15 秒内与上一个中文词形成词对时自动记录 bigram。
- 更新 `lastCommittedRune`，清空缓冲。

#### 智能邮箱与网址

| 触发 | 行为 |
| --- | --- |
| 编码后输入 `@` | 进入 `email` 模式，按 `gmail.com/qq.com/163.com...` 生成完整邮箱候选 |
| `http`/`https`/`ftp` 后输入 `:` | 自动补全 `://` 并进入 `url` 模式 |
| `www` 后输入 `.` | 进入 `url` 模式 |
| URL 末尾输入 `.` 后的 TLD 前缀 | 按 `.com/.cn/.net/.org/.com.cn/.io/.ai/.gov.cn/.edu.cn` 补全 |
| 智能模式下输入标点 | 先上屏当前高亮地址，再追加标点，避免误触翻页 |

#### 中文标点

`zhPunctMap` 覆盖 `, . ? ! : ; ( ) < > [ ] \ ^ _ ~ $`，并特殊处理：

- 小数点前是数字时保留半角 `.`。
- 双引号/单引号在开合状态间交替。
- `^` → `……`，`_` → `——`，`$` → `￥`。

### 4.7 Win32 外壳：`internal/win32`

#### 4.7.1 `win32_windows.go`：系统 API 与键盘钩子

| 能力 | 关键函数/类型 |
| --- | --- |
| 单实例互斥 | `AcquireSingleInstanceMutex`（`Local\QinShuIME_SingleInstance_Mutex`） |
| DPI | `EnableDPIAwareness`、`GetSystemDPI`（96–480） |
| 图标 | `LoadIconFromFile`、`DestroyIconHandle` |
| 上屏 | `SendUnicodeText`、`SendUnicodeTextAsync`（串行队列 + `SendInput`） |
| 光标定位 | `GetCaretScreenPos`（`GetGUIThreadInfo` + `ClientToScreen`，失败回退鼠标位） |
| 键盘钩子 | `InstallHook`、`KeyboardHook.Uninstall`、`lowLevelKeyboardProc` |
| 被动 Shift 观察 | `InstallPassiveShiftObserver`，仅观察不吞键，兼容 Electron/Chromium |
| 虚拟键映射 | `vkToKeyAndRune`、`vkOEMMap`、`specialVKMap` |
| 系统交互 | `ShowMessageBox`、`OpenFolderInExplorer`、`LaunchElevated` |

**钩子行为：**

- 忽略 `LLKHF_INJECTED` 注入按键，避免自身 `SendInput` 递归。
- `Win` 键组合直接放行。
- 单独按下并释放 Shift 视为中英文切换；期间按其他键则取消。
- CapsLock 开启且无编码缓冲时，字母键直接放行，保证大写英文正常输入。

#### 4.7.2 `ui_windows.go`：悬浮窗与应用生命周期

**`App`** 管理：

- 状态栏窗口（`QinShuStatusBarClass`，252×36 逻辑像素）。
- 候选窗（`QinShuCandidateClass`，横向动态宽度，最大 960 逻辑像素；竖向按候选数计算高度）。
- 三套字体：微软雅黑 UI 16/15/12 加粗或常规。
- GDI 双缓冲绘制、主题、候选命中区域、拖拽、右键菜单、更新检查、退出清理。

**状态栏点击区域：**

| 区域 | 功能 |
| --- | --- |
| `x < 68` | 拖拽移动状态栏，释放时保存位置 |
| `68–104` | 切换中/英文 |
| `104–140` | 循环切换混输/五笔/拼音 |
| `140–176` | 切换中英文标点 |
| `176–214` | 切换模糊音 |
| `> 214` | 退出程序 |

**右键菜单能力：**

- 输入模式、模糊音总开关、南方预设、全开/全关、12 组细项。
- 四码自动上屏、五码顶字、反查提示、横/竖候选、整句学习、Ctrl+Space。
- 三套主题、编辑短语、打开数据目录、重载词库。
- 查看局域网配对码、检查更新、退出。

**退出流程：** 隐藏并销毁两个窗口 → 卸载钩子 → `PostQuitMessage` → `eng.Flush()` 刷盘。

#### 4.7.3 `pipe_windows.go`：命名管道服务端

- 管道名：`\\.\pipe\QinShuIME`。
- 安全描述符：`D:(A;;GA;;;WD)(A;;GA;;;AC)S:(ML;;NW;;;LW)`，允许桌面进程与 AppContainer 连接，并设置低完整性标签。
- 最多 255 个实例，4KB 读写缓冲。
- accept 循环每连接启动独立协程，处理完立即创建下一个实例，避免高频打字丢键。
- 单连接读取上限 512 字节，按换行分帧。

### 4.8 局域网同步服务：`internal/lansync`

见[第 7 章](#7-局域网同步子系统)。

### 4.9 在线更新：`internal/updater`

| 函数 | 说明 |
| --- | --- |
| `CompareVersions(a, b)` | 点分数字版本比较，忽略 `v/V` 前缀与 `-/+` 后缀 |
| `CheckLatest(ctx, current)` | 请求 GitHub Releases API，返回最新桌面安装包信息 |
| `CheckLatestFromURL(ctx, url, current)` | 可注入测试地址的版本 |
| `DownloadInstaller(ctx, info)` | 下载到系统临时目录，校验 ≥64KiB 且文件头为 `MZ` |

筛选规则：

- 跳过 `draft` / `prerelease`。
- 标签必须以 `v` 开头。
- 资产名必须匹配 `qinshu-setup-*.exe`。
- 在多个版本中按语义版本取最高。

### 4.10 命令行工具：`cmd/qinshu-cli`

用途：

- 无 UI 体验输入法：逐行输入编码，输出候选或自动上屏文本。
- 交互命令：`:mode`、`:fuzzy`、`:phrase`、`:add`、`:import`、`:stats`、`:quit`。
- 批量导入：`-import-kind wubi|pinyin -import-file <path>`。

它是验证引擎行为、排查词库问题和脚本化导入的轻量入口。

### 4.11 Android 词库编译器：`cmd/dictbuild`

将桌面文本词库编译为 Android 只读二进制 `qinshu.qdict`：

| 阶段 | 说明 |
| --- | --- |
| 读取 `pinyin.txt` | 构建全拼、简拼、T9 三套索引 |
| 读取 `english.txt` | 词条按字典序排序，支持二分前缀查询 |
| 读取 `emoji_pinyin.txt` | 拼音 → Emoji 列表 |
| 权重调整 | `adjustCommonWeight` 对常用单字/高频词强置顶，对生僻字/冷门词降权 |
| 去重排序 | 每个 Key 下降序，限制每键条目数 |
| 字符串池 | 全量 UTF-8 去重，Key 与词条均存偏移+长度 |
| 写文件 | 72 字节 Header + 各段表 + 字符串池 |

每键上限：全拼 40、简拼 12、T9 15、Emoji 8。T9 索引仅收录单音节、2–4 字常用词及 5 字以上高频词，总键长不超过 16。

---

## 5. TSF 原生前端（C++）

### 5.1 组件职责

| 文件 | 职责 |
| --- | --- |
| `dllmain.cpp` | DLL 入口、COM 类工厂、注册/注销 COM 服务、TSF Profile、能力类别 |
| `text_service.h/.cpp` | `CQinShuTextService` 实现 TSF 文本服务与按键事件接收 |
| `pipe_client.h/.cpp` | 命名管道客户端、协议编解码、后端自动拉起 |
| `guids.h` | CLSID、Profile GUID、语言 ID、管道名 |
| `QinShuTSF.def` | 导出 `DllCanUnloadNow`、`DllGetClassObject`、`DllRegisterServer`、`DllUnregisterServer` |
| `CMakeLists.txt` | C++17、静态 CRT `/MT`、`/Os`、链接 `ole32/advapi32/shlwapi/user32/uuid` |

### 5.2 COM 注册与系统集成

`DllRegisterServer` 依次执行：

1. **注册 COM 类**：`HKEY_CLASSES_ROOT\CLSID\{7D4A9C1E-...}`，`InprocServer32` 指向 DLL，线程模型 `Apartment`。
2. **注册 TSF Profile**：`ITfInputProcessorProfileMgr::RegisterProfile`，语言 `zh-CN`，名称“Qin书”。
3. **注册能力类别**：
   - `GUID_TFCAT_TIP_KEYBOARD`
   - `GUID_TFCAT_TIPCAP_IMMERSIVESUPPORT`（UWP/现代应用）
   - `GUID_TFCAT_TIPCAP_SYSTRAYSUPPORT`
   - `GUID_TFCAT_TIPCAP_INPUTMODECOMPARTMENT`
   - `GUID_TFCAT_TIPCAP_UIELEMENTENABLED`
   - `GUID_TFCAT_TIPCAP_SECUREMODE`

`DllUnregisterServer` 按相反顺序清理。

### 5.3 `CQinShuTextService` 接口实现

| 接口 | 关键方法 | 作用 |
| --- | --- | --- |
| `ITfTextInputProcessorEx` | `ActivateEx` / `Deactivate` | 初始化线程管理器、按键事件接收器、隔间监听、焦点通知 |
| `ITfThreadMgrEventSink` | `OnSetFocus` | 焦点变化时通知 Go 后端隐藏候选窗 |
| `ITfKeyEventSink` | `OnTestKeyDown` / `OnKeyDown` / `OnTestKeyUp` / `OnKeyUp` | 按键转发、吞键、上屏 |
| `ITfCompartmentEventSink` | `OnChange` | 系统关闭键盘隔间时立即重新打开 |

**关键修复：`EnsureKeyboardOpen`**

- 设置 `GUID_COMPARTMENT_KEYBOARD_OPENCLOSE = 1`。
- 设置 `GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION = TF_CONVERSIONMODE_NATIVE`。
- 如不打开该隔间，TSF 不会向中文输入法派发按键。

### 5.4 按键处理与上屏

- **按键过滤**：放行 Win 键组合、Alt 组合；Shift 只标记“单独按下”，不吞 `KeyUp`，避免宿主 Shift 粘滞。
- **按键转换**：`TranslateKeyToChar` 显式对齐 Shift/CapsLock 状态后调用 `ToUnicode`，避免宿主缓存滞后。
- **光标定位**：`CCaretPosEditSession` 通过 `ITfContextView::GetTextExt` 取 Range 矩形，返回 `bottom + 6`；失败回退鼠标坐标。
- **上屏**：`CCommitEditSession` 通过 `ITfInsertAtSelection::InsertTextAtSelection` 写入文本，折叠 Range 并更新选区。
- **重复调用保护**：`thread_local g_hasPendingResp` 缓存 `OnTestKeyDown` 的结果，`OnKeyDown` 直接复用，防止同一按键被处理两次。

### 5.5 命名管道客户端与后端拉起

- 连接 `\\.\pipe\QinShuIME`；若 `ERROR_PIPE_BUSY`，最多等待 15ms。
- 若 `ERROR_FILE_NOT_FOUND` 且当前不是焦点命令，调用 `TryLaunchBackendIfMissing`：
  - 在 DLL 同目录查找 `Qin书.exe`。
  - 以 `DETACHED_PROCESS | CREATE_NO_WINDOW` 启动 `Qin书.exe --tsf`。
  - 3 秒内最多尝试一次，避免高频打字时反复拉起。
- 协议：

| 请求 | 格式 | 响应 |
| --- | --- | --- |
| 按键 | `K <vk> <ch_hex> <ctrl> <alt> <shift> <x> <y>\n` | `P\n` 放行 / `E\n` 吞键 / `C <hex UTF-8>\n` 上屏 |
| Shift 单击 | `S <x> <y>\n` | `E\n` 或 `C <hex>\n` |
| 焦点 | `F 0\n` / `F 1\n` | `E\n` |

- 响应解析：`E` → 吞键；`C ` → 解码十六进制 UTF-8 并原生上屏；其他 → 放行。

### 5.6 构建

```powershell
cmake -S tsf -B build-tsf-x64 -A x64
cmake --build build-tsf-x64 --config Release

cmake -S tsf -B build-tsf-x86 -A Win32
cmake --build build-tsf-x86 --config Release
```

产物约 150KB，静态链接 CRT，无 VC++ 运行库依赖。

---

## 6. 词库与数据格式

### 6.1 文本词库

#### `data/wubi86.txt`

```text
# 格式：五笔编码<TAB>词条<TAB>权重
a	工	5000
aaaa	工	3363
aaaa	恭恭敬敬	1662
```

- 编码统一小写。
- 同编码多词条按权重降序；同权重按词条字典序。
- 权重缺失时默认 `100`。

#### `data/pinyin.txt`

```text
# 格式：词条<TAB>带空格拼音<TAB>权重
的	de	2600
是	shi	2599
```

- 也兼容“拼音在前、词条在后”的列顺序（以首列是否为纯 ASCII 拼音判断）。
- 拼音音节可用空格或 `'` 分隔。
- 单字额外写入 `charToPinyin`，用于反查与五笔词派生拼音。
- 多音节词同时写入全拼键与简拼键。

#### `data/english.txt`

```text
# 格式：word<TAB>weight
and	2500
the	2500
```

- 仅索引前 4 个字母，查询时再做完整前缀过滤。
- Android 端按完整字典序排序以支持二分区间检索。

#### `data/phrases.txt`

```text
缩写=短语内容
qs=Qin书输入法
dt=$year-$month-$day $hour:$minute:$second
```

- 支持 `=` 或 Tab 分隔。
- 同一缩写可多行，按书写顺序排列。
- 支持 `$year/$month/$day/$hour/$minute/$second/$weekday`。

#### `data/emoji_pinyin.txt`

```text
pinyin	emoji1,emoji2,...
kaixin	...
gaoxing	...
```

- 第二列为逗号分隔的 Unicode Emoji 列表。
- 仅用于 Android `qdict` 编译，生成拼音 → Emoji 键。

### 6.2 `qinshu.qdict` v1 二进制格式

文件由 `cmd/dictbuild` 生成，Android `QDictReader` 以只读 mmap 解析。

#### Header（72 字节，全部小端）

| 偏移 | 类型 | 字段 |
| --- | --- | --- |
| 0 | 4 字节 | Magic `QDCT` |
| 4 | uint32 | 版本号 `1` |
| 8 | uint32 | flags（当前为 0） |
| 12 | uint32 | 全拼 Key 数量 |
| 16 | uint32 | 全拼 Key 表偏移 |
| 20 | uint32 | 全拼 Entry 表偏移 |
| 24 | uint32 | 简拼 Key 数量 |
| 28 | uint32 | 简拼 Key 表偏移 |
| 32 | uint32 | 简拼 Entry 表偏移 |
| 36 | uint32 | T9 Key 数量 |
| 40 | uint32 | T9 Key 表偏移 |
| 44 | uint32 | T9 Entry 表偏移 |
| 48 | uint32 | 英文 Entry 数量 |
| 52 | uint32 | 英文 Entry 表偏移 |
| 56 | uint32 | Emoji Key 数量 |
| 60 | uint32 | Emoji Key 表偏移 |
| 64 | uint32 | Emoji Entry 表偏移 |
| 68 | uint32 | 字符串池偏移 |

#### Key 记录（12 字节）

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `strOff` | uint32 | 字符串池内偏移 |
| `strLen` | uint16 | 字符串长度 |
| `entryCount` | uint16 | 该 Key 下条目数 |
| `firstIdx` | uint32 | 首个 Entry 在 Entry 表中的下标 |

#### Entry 记录（8 字节）

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `strOff` | uint32 | 词条字符串池偏移 |
| `strLen` | uint16 | 词条长度 |
| `weight` | uint16 | 最终权重（≤60000） |

#### 查询方式

- Key 表按字符串字典序排列，`lookupKeyTable` / `lookupKeyPrefix` 使用二分查找。
- Entry 在构建期已按权重降序，读取时直接截取前 `limit` 条，无需运行时排序。
- 英文表按完整单词字典序，支持 `lookupEnglishExact` 与 `lookupEnglishPrefix`。
- 字符串池去重，所有 Key/词条仅存偏移与长度，脏内存为 0。

### 6.3 用户数据文件

#### `config.json`

见 [4.2](#42-配置模块internalconfig)。首次运行自动生成，包含随机 6 位 `lan_sync_pin`。

#### `user_dict.json`

```json
{
  "wubi":    { "aaaa": { "工": 1200 } },
  "pinyin":  { "zhongguo": { "中国": 2600 } },
  "english": { "hello": { "hello": 800 } },
  "phrase":  { "qs": { "Qin书输入法": 600 } },
  "command": { "rq": { "2026年12月04日": 300 } },
  "bigram":  { "盘中": { "监控": 1800 } }
}
```

#### `phrases.txt`

自定义短语文件，格式同内置短语。局域网合并后会原子重写。

#### `sync_oplog.jsonl`

每行一个 `DeltaOp` JSON。启动时加载并恢复最大 `seq`；超过 6000 条自动压缩，同一 key 仅保留最后状态。

#### `lan_sync_peers.json`

```json
{
  "server_id": "win-xxxxxxxxxxxx",
  "peers": {
    "and-xxxxxxxxxxxx": {
      "device_id": "and-xxxxxxxxxxxx",
      "device_name": "Xiaomi 14",
      "last_pulled_seq": 120,
      "last_pushed_seq": 118,
      "last_sync_unix_ms": 1790000000000
    }
  }
}
```

---

## 7. 局域网同步子系统

### 7.1 拓扑与门控

```mermaid
flowchart TB
    subgraph PC["Win11 桌面端（被动服务端）"]
        SRV["lansync.Server"]
        OP["sync_oplog.jsonl"]
        PEER["lan_sync_peers.json"]
        DICT["Dictionary"]
        SRV --> DICT
        SRV --> OP
        SRV --> PEER
    end

    subgraph P1["手机 A（主动端）"]
        A1["LanSyncManager"]
        A2[("SQLite 用户词库")]
        A1 <--> A2
    end

    subgraph P2["手机 B（主动端）"]
        B1["LanSyncManager"]
        B2[("SQLite 用户词库")]
        B1 <--> B2
    end

    A1 -->|"每日首次 Wi-Fi 打字<br/>UDP 发现 + HTTP peek/delta"| SRV
    B1 -->|"每日首次 Wi-Fi 打字<br/>UDP 发现 + HTTP peek/delta"| SRV
```

- 桌面端随 `Qin书.exe` 启动，只被动监听，不扫描、不广播，空闲 0% CPU。
- 每台手机独立水位线，天然支持“一电脑多手机”星型汇聚。
- 手机端不开放监听端口、不常驻后台，仅在 `onStartInputView` 做一次轻量门控。

### 7.2 网络接口

| 接口 | 方法 | 端口 | 说明 |
| --- | --- | --- | --- |
| `/api/sync/peek` | GET | TCP 47891 | 约 120 字节预检，返回是否有增量 |
| `/api/sync/delta` | POST | TCP 47891 | 一次性双向增量交换 |
| UDP 发现 | UDP | 47890 | 接收 `QINSHU_DISCOVER:<GroupHash>` 并单包应答 |

#### Peek 查询参数

| 参数 | 说明 |
| --- | --- |
| `device_id` | 手机端设备 ID |
| `client_seq` | 手机本地最新 rev |
| `client_pulled_seq` | 手机上次从电脑拉到的 server_seq |

#### Peek 响应

```json
{
  "ok": true,
  "server_id": "win-xxxxxxxxxxxx",
  "server_name": "DESKTOP-ABC",
  "server_seq": 128,
  "server_pulled_seq": 120,
  "has_delta": true
}
```

#### Delta 请求

```json
{
  "device_id": "and-xxxxxxxxxxxx",
  "device_name": "Xiaomi 14",
  "client_seq": 42,
  "client_pulled_seq": 120,
  "ops": [ { "kind": "freq", "source": "pinyin", "code": "zhongguo", "word": "中国", "bonus": 2600, "updated_at_ms": 1790000000000 } ]
}
```

#### Delta 响应

```json
{
  "ok": true,
  "server_id": "win-xxxxxxxxxxxx",
  "server_name": "DESKTOP-ABC",
  "server_seq": 129,
  "server_pulled_seq": 42,
  "applied_from_peer": 3,
  "full_snapshot": false,
  "ops": [ ... ]
}
```

### 7.3 安全机制

| 机制 | 实现 |
| --- | --- |
| 配对码 | 首次运行随机生成 6 位数字，保存于 `config.json` |
| 请求签名 | `HMAC-SHA256(pin, ts + "\n" + body)`，请求头 `X-QinShu-Ts`、`X-QinShu-Sig` |
| 防重放 | 时间戳与服务端偏差不得超过 ±180 秒 |
| UDP 不暴露明文 | 使用 `SHA-256("qinshu-lan:" + pin)` 前 8 字节作为 GroupHash |
| 请求体上限 | 4 MiB |
| 防火墙 | 安装器仅对专用网络放行 TCP 47891 / UDP 47890 |

### 7.4 同步时序

```mermaid
sequenceDiagram
    autonumber
    participant Phone as Android LanSyncManager
    participant UDP as 桌面 UDP 47890
    participant HTTP as 桌面 HTTP 47891
    participant Dict as Dictionary
    participant Log as sync_oplog

    Phone->>Phone: 检查今日是否已成功 / 网络句柄与退避
    Phone->>Phone: 尝试缓存 IP 直连
    alt 无缓存或失败
        Phone->>UDP: QINSHU_DISCOVER 加 GroupHash
        UDP-->>Phone: server_id / http_port / server_seq
    end
    Phone->>HTTP: GET /api/sync/peek + HMAC
    HTTP->>Dict: SyncSeq / HasSyncableData
    HTTP-->>Phone: has_delta
    alt 有增量
        Phone->>Phone: exportFullSnapshotOps 或 exportDeltaOps
        Phone->>HTTP: POST /api/sync/delta + HMAC
        HTTP->>Dict: ExportFullSnapshot / ExportDelta（先导出）
        HTTP->>Dict: MergeDelta（后合并）
        Dict->>Log: 追加变更
        HTTP-->>Phone: 电脑增量 + 水位线
        Phone->>Phone: mergeRemoteOps（CRDT）
        Phone->>Phone: 更新 lanLastPulledSeq / lanLastPushedSeq
    end
```

### 7.5 合并规则

| 数据 | 规则 |
| --- | --- |
| 词频加分 | `max(local, remote)`，封顶 15000 |
| 置顶 | 按 `updated_at_ms` LWW |
| 删除 | 软删除墓碑，按时间戳 LWW |
| 短语 | `(abbr, content)` 去重并集；删除按 LWW |
| 五笔词频 | 桌面端合并时忽略手机上传的 `wubi` 操作 |
| 电脑 → 手机 | 多字五笔熟词自动派生为拼音词频下发 |
| 回弹防护 | 手机合并远端词频时保持本地 `rev` 不变，避免下次回推 |

### 7.6 手机端门控策略

`LanSyncManager.tryDailyAutoSync` 的三段式门控：

1. **成功锁全天**：只有真正连上电脑完成检查（无论是否有增量）才写入 `lanLastSuccessDate`，当天不再触发。
2. **切网重置**：通过 `NetworkCapabilities` 的 `networkHandle` 识别 Wi-Fi/以太网切换，切换后清零冷却立即允许重试。
3. **退避重试**：同一局域网未找到电脑时，按 15 分钟 → 60 分钟退避，单网每日最多 3 次；仅在用户实际唤起键盘时执行。

---

## 8. Android 端

### 8.1 工程配置

| 项 | 值 |
| --- | --- |
| 包名 | `com.qinshu.ime` |
| 语言 | Kotlin 2.0.21 |
| AGP | 8.7.3 |
| compileSdk / targetSdk / minSdk | 35 / 34 / 24 |
| 运行时依赖 | 仅 Kotlin 标准库，无 Compose / AppCompat / 第三方库 |
| 词库 | `assets/qinshu.qdict`，`androidResources.noCompress += "qdict"` |
| 签名 | 支持 CI Secrets 注入正式签名；未配置时使用 debug 签名 |

### 8.2 Android 架构

```mermaid
flowchart TB
    subgraph Service["输入法服务层"]
        IMS["QinShuImeService<br/>InputMethodService"]
    end

    subgraph Engine["解码内核"]
        PE["PinyinEngine<br/>26键 / T9 / 英文 / 算式"]
        FP["FuzzyPinyin<br/>模糊音 / 切分 / T9 映射"]
        SR["SmartRecognizer<br/>算式 / OTP / 邮箱 / 网址 / 快捷指令"]
        QD["QDictReader<br/>mmap 只读词库"]
        UD["UserDictStore<br/>SQLite WAL + LRU"]
    end

    subgraph UI["视图层"]
        CB["CandidateBarView"]
        KB["KeyboardCanvasView"]
        EP["EmojiPanelView"]
        SP["SymbolPanelView"]
        CP["ClipboardPanelView"]
    end

    subgraph Smart["智能能力"]
        LS["LanSyncManager"]
        AU["AppUpdater"]
        ON["OtpNotificationListener"]
        CS["ClipboardStore"]
        SB["SmartCapsuleBus"]
    end

    subgraph Config["配置"]
        PM["PrefsManager"]
    end

    IMS --> PE
    IMS --> CB
    IMS --> KB
    IMS --> EP
    IMS --> SP
    IMS --> CP
    IMS --> LS
    IMS --> CS
    IMS --> SB
    PE --> FP
    PE --> SR
    PE --> QD
    PE --> UD
    IMS --> PM
    ON --> SR
    ON --> SB
    AU --> PM
    LS --> UD
    LS --> PM
```

### 8.3 `QinShuImeService`

`InputMethodService` 子类，负责：

- `onCreate`：初始化 `PrefsManager`、`QDictReader`、`UserDictStore`、`PinyinEngine`、`ClipboardStore`，注册偏好变更监听。
- `onCreateInputView`：构建候选栏、Canvas 键盘、叠加面板容器。
- `onStartInputView`：刷新偏好、判断密码框、触发每日局域网同步、展示空闲胶囊栏。
- 输入处理：
  - `handleCharInput`：区分算式/智能地址/普通标点/字母数字，分别直出或送入引擎。
  - `handleBackspace` / `handleSpace` / `handleEnter`。
  - `commitCandidate`：提交候选、触发词频与 bigram 学习。
  - `commitRawBuffer`：无候选时原样上屏。
- 面板管理：Emoji、符号、剪贴板三面板互斥，键盘与面板切换。
- 主题与显示：三套主题、键盘高度、单手模式、按键预览。
- `onComputeInsets`：让键盘内容区域正确避让系统栏。
- `onTrimMemory`：释放面板与 LRU 缓存。

**密码框保护**：识别 password variation 后，字母直接上屏、禁用剪贴板历史、空闲栏不显示智能胶囊。

### 8.4 `PinyinEngine`

统一解码内核，支持 26 键与九宫格。

#### 查询优先级

1. 实时算式 / 百分比 / 人民币大写（`SmartRecognizer.evaluateExpressionCandidates`）。
2. 智能邮箱模式。
3. 智能网址模式。
4. 数字/算式页模式。
5. 英文模式（`queryEnglishMode`）。
6. 九宫格 T9 模式（缓冲全为 2–9 或分隔符）。
7. 26 键拼音模式（`queryQwertyPinyin`）。

#### 26 键拼音

- 用户短语、快捷指令、模糊展开变体、用户词频。
- 邻键误触纠错：精确匹配不足 3 条且长度 2–10 时，最多尝试 24 次单字母替换。
- 整句 DP：`composeSentences`，2–16 音节、Beam 5、跨度 1–4，跨度奖励 6000/12000/18000。
- 简拼模糊展开、前缀联想、英文兜底（长度 ≥3 时）。
- Emoji 联想：插入到第 3 位附近。

#### 九宫格 T9

- 通过 `FuzzyPinyin.t9ToSyllables` / `t9OnToSyllables` 得到左侧可选音节。
- 支持锁定音节（`lockT9Syllable`），锁定后剩余数字串转拼音精准筛词。
- 模糊音展开 T9 键，叠加用户词频与短语。
- 长串整句：最多 24 位数字，单段最长 12 位。
- 前缀兜底与 Emoji 联想。

#### 选词学习

- 普通拼音/T9 候选按位置调权（600/1500/2500）。
- 整句分段记录 bigram。
- 连续两个短词在 12 秒内先后上屏时，自动把组合词写入拼音词频。
- 英文生词自动学习：按 2–4 字母前缀与全词写入本地词库。

### 8.5 `QDictReader`

- 通过 `AssetFileManager.openFd` + `FileChannel.map(READ_ONLY)` 映射 `qinshu.qdict`。
- 解析 72 字节 Header，缓存各段偏移与数量。
- `lookupKeyTable`：Key 表二分 → Entry 连续读取。
- `lookupKeyPrefix`：二分定位前缀起点 → 顺序扫描最多 `maxKeys` 个 Key。
- `lookupEnglishExact` / `lookupEnglishPrefix`：英文表二分。
- 字符串池读取使用 `ByteBuffer.duplicate()`，避免修改共享 position。
- `close()` 关闭 Channel 与 FileInputStream。

### 8.6 `UserDictStore`

SQLite WAL + 有界 LRU 缓存（512 个 code 桶 + 256 个词拼音缓存）。

#### 表结构

| 表 | 字段 |
| --- | --- |
| `user_freq` | `source, code, word, bonus, last_used_ms, pinned, rev, deleted`，主键 `(source, code, word)` |
| `custom_phrases` | `id, abbr, content, rev, updated_at_ms, deleted` |
| `sync_meta` | `k, v`，保存本地 `local_seq` |

#### 关键能力

| 函数 | 说明 |
| --- | --- |
| `getUserFreqs(source, code)` | 查询某编码下的用户词，按置顶与 bonus 降序，最多 20 条 |
| `effectiveBonus(item)` | `bonus + pinned 25000 + 7 天近期活跃加权（最高 2400）` |
| `boostSelection` | 按位置调权 600/1500/2500，上限 15000 |
| `recordBigram(s)` / `getBigramBonus` | 词对记录与查询，评分 `2200 + bonus*0.65` |
| `learnEnglishWord` | 英文生词按前缀与全词写入 |
| `pinWord` / `deleteUserWord` | 置顶与软删除 |
| `exportDeltaOps` / `exportFullSnapshotOps` | 生成与桌面端对齐的 JSON 增量 |
| `mergeRemoteOps` | CRDT 合并远端操作 |
| `importDesktopUserDictJson` / `exportDesktopUserDictJson` | 与桌面 `user_dict.json` 互通 |
| `importPhrasesTxt` | 导入桌面 `phrases.txt` |

### 8.7 `FuzzyPinyin`

完整移植桌面版 `internal/fuzzy`，并新增：

- `t9ToSyllables`：T9 数字串 → 合法单音节列表。
- `t9OnToSyllables`：省略 `g` 的 `-ong` 变体映射。
- `adjacentKeys`：26 键邻键容错映射。
- `expandT9Digits`：T9 模糊音展开。
- `expandT9ToPinyinCandidates`：锁定音节后剩余数字转拼音候选。
- `segmentT9`：数字串音节切分。

### 8.8 `SmartRecognizer` 与智能胶囊

| 能力 | 说明 |
| --- | --- |
| 算式计算 | 递归下降解析 `+ - * / %` 与括号，输出结果与 `原式=结果` |
| 人民币大写 | `=1280.5` → `壹仟贰佰捌拾元伍角` |
| OTP 提取 | 关键词 + 4–8 位数字，过滤年份样式 |
| URL/Email/手机/快递单号 | 正则提取，生成可一键上屏的胶囊 |
| 智能邮箱 | 常用域名补全 |
| 智能网址 | 常见 TLD 补全 |
| 快捷指令 | `rq/sj/xq/fh/http/www` |

`SmartCapsule` 带 TTL（验证码 3 分钟、其他 5 分钟），`SmartCapsuleBus` 为进程内共享槽，`OtpNotificationListener` 仅在用户授予通知使用权时从短信通知中提取验证码。

### 8.9 `LanSyncManager`

见 [7.6](#76-手机端门控策略)。补充：

- 设备 ID 首次生成并持久化：`and-<12 位随机十六进制>`。
- 优先使用缓存 IP 直连，失败后 UDP 广播发现。
- 若 `server_id` 变化（换了电脑），重置拉取水位线并触发全量合并。
- 同步结果摘要写入 `lanLastSyncSummary`，设置页可查看。
- 手动同步 `syncNowManual` 不受每日门控限制。

### 8.10 UI 层

| 组件 | 职责 |
| --- | --- |
| `KeyboardCanvasView` | 单 View Canvas 自绘键盘；26 键、九宫格、数字/算式页；按键气泡；单手模式；空格滑动移光标；退格左滑清空；T9 音节栏 |
| `CandidateBarView` | 顶部候选栏 + 空闲智能胶囊栏 + 工具入口 |
| `SymbolPanelView` | 常用/中文/英文/数学/序号/特殊 6 类符号；成对符号自动把光标移入中间 |
| `EmojiPanelView` | 纯 Unicode Emoji 分类面板；拼音反查；常用页签按点击频次排序；长按肤色变体 |
| `ClipboardPanelView` | 最多 20 条剪贴板历史；置顶、清空未置顶 |
| `WeChatEmojiDrawable` | 用 Canvas 矢量绘制微信常用表情标签，上屏仍提交 `[标签]` 文本 |

### 8.11 设置页与更新

`SettingsActivity` 提供：

- 启用输入法、切换输入法、通知使用权引导。
- 九宫格/26 键切换、模糊音总开关与 12 组细项、Emoji 联想、剪贴板智能提取、按键预览、震动。
- 键盘高度（88%/100%/115%）、单手模式。
- 三套主题。
- 局域网同步开关、配对码、电脑 IP、状态与手动同步。
- 在线检查更新与 APK 下载安装。
- 从本地文件导入桌面 `user_dict.json`。

`AppUpdater`：

- 过滤 `android-v*` 标签，选择最高版本。
- 下载 APK 到 `cache/updates`，校验 ≥1MB 且文件头 `PK`。
- 若存在 `.apk.sha256` 资产，校验 SHA-256。
- 通过自研只读 `ApkFileProvider` 拉起系统安装器。

### 8.12 权限与隐私

| 权限/组件 | 用途 |
| --- | --- |
| `INTERNET` | 局域网同步与主动检查更新 |
| `ACCESS_NETWORK_STATE` | 判断当前是否 Wi-Fi/以太网 |
| `REQUEST_INSTALL_PACKAGES` | 应用内更新安装 APK |
| `BIND_NOTIFICATION_LISTENER_SERVICE` | 可选：读取短信通知提取验证码 |
| `BIND_INPUT_METHOD` | 系统输入法服务 |

隐私设计：

- 日常打字完全离线。
- 验证码、剪贴板提取纯本地正则处理，不上传。
- 局域网同步使用用户配对码签名，仅限同一局域网。
- 更新仅在用户主动点击时访问 GitHub。

---

## 9. 安装、构建与运行

### 9.1 环境要求

| 目标 | 要求 |
| --- | --- |
| 桌面 Go 程序 | Go 1.22+、Windows 11 |
| TSF DLL | Visual Studio Build Tools（MSVC）、CMake 3.20+ |
| 安装包 | Inno Setup 6（CI 自动安装） |
| Android | JDK 17、Android SDK 35、Gradle 8.10.2 |

### 9.2 桌面端本地构建

```powershell
# 运行单元测试
go test -v ./...

# 编译主程序（无控制台窗口、去除符号与调试信息）
go build -ldflags="-H windowsgui -s -w" -o "Qin书.exe" ./cmd/qinshu

# 或直接运行脚本
.\仅编译EXE.bat
.\编译并运行_Qin书.bat
```

`编译并运行_Qin书.bat` 会先跑 `go test ./...`，再尝试用 `rsrc` 或 `windres` 嵌入图标，最后编译并启动。

### 9.3 TSF DLL 构建

```powershell
cmake -S tsf -B build-tsf-x64 -A x64
cmake --build build-tsf-x64 --config Release

cmake -S tsf -B build-tsf-x86 -A Win32
cmake --build build-tsf-x86 --config Release
```

将产物重命名为 `QinShuTSF_x64.dll` / `QinShuTSF_x86.dll`，与 `Qin书.exe`、`data/`、`assets/` 放在同一目录。

### 9.4 运行模式

```powershell
# TSF 后端服务模式（安装版 / 语言栏）
.\Qin书.exe --tsf

# 绿色便携模式（全局键盘钩子）
.\Qin书.exe
```

安装版通过 `Win + Space` 切换到“Qin书”；便携版直接双击运行即可。

### 9.5 安装与卸载

**安装脚本 `安装_Qin书TSF.bat`：**

1. 自动请求管理员权限。
2. 结束旧进程，复制 `Qin书.exe`、`QinShuTSF_x64.dll`、可选 x86 DLL、`data/`、`assets/` 到 `C:\Program Files\QinShu`。
3. 占用文件时先改名为 `.old.<随机数>` 再复制。
4. `regsvr32` 注册 x64 与 x86 TSF。
5. 创建开机自启快捷方式，参数 `--tsf`。
6. 添加专用网络防火墙规则（TCP 47891 / UDP 47890）。
7. 启动 `Qin书.exe --tsf`。

**Inno Setup 安装包**（`installer/qinshu.iss`）：

- 安装到 `{autopf}\QinShu`。
- `[InstallDelete]` 清理历史 `*.old.*`。
- 安装前 `taskkill` 并通过 `UnlockFileIfLocked` 重命名被占用文件。
- 注册 TSF、配置防火墙、创建启动项、启动程序。
- 卸载时反注册 DLL、删除防火墙规则；不删除 `%APPDATA%\QinShu\data`。

**卸载脚本 `卸载_Qin书TSF.bat`：** 结束进程 → `regsvr32 /u` → 删除启动项与防火墙规则 → 删除安装目录，保留用户数据。

### 9.6 Android 构建

```bash
# 1. 编译 qdict 词库
go run ./cmd/dictbuild \
  -data data \
  -out android/app/src/main/assets/qinshu.qdict

# 2. 编译 APK
cd android
./gradlew testReleaseUnitTest assembleRelease
```

CI 使用 `gradle 8.10.2`，可通过 Secrets 注入正式签名：

- `ANDROID_KEYSTORE_BASE64`
- `ANDROID_KEYSTORE_PASSWORD`
- `ANDROID_KEY_ALIAS`
- `ANDROID_KEY_PASSWORD`

### 9.7 测试命令

```bash
# Go 全部测试
go test -v ./...

# 重点模块
go test -v ./internal/dict ./internal/engine ./internal/fuzzy
go test -v ./internal/lansync ./internal/config ./internal/updater
go test -v ./cmd/dictbuild

# Android 单元测试
cd android && ./gradlew testReleaseUnitTest
```

### 9.8 CI/CD 流水线

**`build-win11.yml`：**

1. 确定版本标签（tag 或 `v<AppVersion>.<run_number>`）。
2. Go 1.22 测试。
3. `rsrc` 嵌入图标。
4. 编译 `Qin书.exe`。
5. CMake 编译 x64/x86 TSF DLL。
6. 打包 `dist/Qin书`、ZIP、Portable EXE。
7. Inno Setup 生成单文件安装包。
8. 上传 Artifact；tag 触发时发布 GitHub Release。

**`build-android.yml`：**

1. 编译并测试 `cmd/dictbuild`，生成 `qinshu.qdict`。
2. JDK 17 + Gradle 8.10.2。
3. 可选解码签名证书。
4. `testReleaseUnitTest assembleRelease`。
5. 生成 APK SHA-256，`apksigner` 校验。
6. 上传 Artifact；tag 触发时发布 Release。

### 9.9 常见问题

| 现象 | 排查 |
| --- | --- |
| 语言栏找不到“Qin书” | 以管理员运行 `regsvr32` 注册对应位数 DLL；确认 `Win + Space`；重启宿主应用 |
| 能切换但打不出候选 | 确认 `data/` 词库存在；右键状态栏“重新加载词库”；检查后端 `Qin书.exe --tsf` 是否运行 |
| 五笔四码没有自动上屏 | 混输模式下若该 4 码可能是拼音前缀，会主动不自动上屏，避免截断拼音长词 |
| 局域网同步失败 | 确认同一 Wi-Fi、配对码一致、防火墙允许专用网络、端口 47891/47890 未被占用 |
| 升级后词库丢失 | 检查 `%APPDATA%\QinShu\data`；安装目录下的 `portable.flag` 会切换为便携数据目录 |
| Android 无法安装更新 | 需允许“安装未知应用”；APK 使用 debug 签名时覆盖正式签名需先卸载 |

---

## 10. 关键机制专题

### 10.1 输入模式与自动上屏

| 模式 | 固定行为 |
| --- | --- |
| 纯五笔 | 四码唯一自动上屏；第五码顶字上屏；`z` 通配 |
| 纯拼音 | 全拼/简拼/模糊音/整句；不自动上屏 |
| 五笔拼音混输 | 4 码内同时查询五笔与拼音；仅当五笔精确唯一、拼音无精确候选且不可能是拼音前缀时自动上屏 |

### 10.2 模糊音与简拼

- 12 组规则可按需开关，默认启用 `z_zh/c_ch/s_sh/l_n/an_ang/en_eng/in_ing`。
- 模糊变体仅轻微降权（0.96），排序主要由词频决定。
- 简拼支持两种索引：纯首字母（`zhongguo` → `zg`）与完整声母（`zhongguo` → `zhg`）。
- 简拼首字母模糊展开覆盖 `l_n/f_h/r_l/k_g`。

### 10.3 整句 DP 与 Top-K 联想

- 桌面与 Android 均实现 Beam DP，桌面支持 2–16 音节，Android 26 键 2–16、T9 最长 24 位。
- 跨度奖励鼓励长词，避免逐字拼凑。
- 模糊变体参与 DP，但跨度奖励不随模糊权重衰减，保证“我是南方人”这类高频模糊组合不被精确生僻字压制。
- 末尾未完成音节通过精确前缀枚举生成 Top-K 联想，而不是简单字母序扫描。
- 已学词对可提供“前缀直达”捷径。

### 10.4 用户词频与 bigram

| 行为 | 权重变化 |
| --- | --- |
| 首页首位选词 | +600 |
| 首页非首位 | +1500 |
| 第 2 页及以后 | +2500 |
| 手动造词/整句学习 | 2200 |
| 记录词对 | 1800 |
| 单条上限 | 15000 |

Android 端额外叠加：

- 置顶：+25000。
- 7 天内使用过：最高 +2400 的近期活跃加权。

### 10.5 反查提示

- 五笔候选显示拼音：单字查 `charToPinyin`；2–4 字词按单字拼音拼接。
- 拼音候选显示五笔：优先查 `wordToWubi`；多字词按五笔取码规则拼出提示码。
- 模糊音命中时提示加 `模糊|` 前缀。

### 10.6 智能识别

| 能力 | 桌面 | Android |
| --- | --- | --- |
| 智能邮箱 | 支持 | 支持 |
| 智能网址 | 支持 | 支持 |
| 快捷指令 | `rq/sj/xq/fh/http/https/www/ftp` | `rq/sj/xq/fh/http/www` |
| 算式计算 | 不支持 | 支持 |
| 人民币大写 | 不支持 | 支持 |
| OTP/剪贴板胶囊 | 不支持 | 支持 |

### 10.7 资源占用优化

- Go 侧 `GCPercent=60`、`MemoryLimit=160MB`。
- 词库键表有序化，查询使用二分而非全表扫描。
- 用户词频与配置均采用防抖异步落盘，键盘热路径不做同步磁盘 I/O。
- 候选窗 GDI 双缓冲，避免闪烁与重复绘制。
- 命名管道每连接独立协程，accept 循环立即重建实例。
- Android 使用 mmap 只读词库、SQLite WAL、LRU 缓存，零启动反序列化。

### 10.8 安全与隐私

- 桌面端不主动上传任何用户数据；仅“检查更新”时访问 GitHub，局域网同步仅在本地网络被动监听。
- 局域网同步需要配对码 HMAC 签名，并限制时间窗口。
- Android 通知监听为可选权限，仅本地正则提取。
- 密码框禁用剪贴板历史与智能胶囊。
- 更新包校验文件头（PE `MZ` / APK `PK`）与大小，Android 额外校验 SHA-256。

---

## 11. 测试体系

### 11.1 Go 测试

| 文件 | 覆盖重点 |
| --- | --- |
| `internal/engine/engine_test.go` | 五笔 86、四码自动上屏、五码顶字、`z` 通配、拼音模糊整句、自动学习、混输快捷键、智能邮箱/网址、英文模式、候选提权、bigram 学习 |
| `internal/dict/dict_test.go` | 整句组词、前缀搜索、自定义短语与动态变量、导入去重、动态词频持久化、`anzuo`/`huizhou` 直配、`-on` 简写连续组词、增量输入不空屏、五笔词派生拼音同步、Top-K 与 bigram |
| `internal/fuzzy/fuzzy_test.go` | 未完成前缀切分、u/v 容错与模糊展开、拼音前缀判定、`-on → -ong` 连续切分 |
| `internal/lansync/server_test.go` | 多手机星型增量同步、首次全量握手、增量跳过、五笔保护 |
| `internal/config/config_test.go` | 旧配置补齐 `lan_sync_pin`、旧数据迁移、安装目录识别 |
| `internal/updater/updater_test.go` | 版本比较、忽略 Android Release、选择最高桌面安装包、下载 PE 校验 |
| `cmd/dictbuild/main_test.go` | T9 映射、常用权重排序、qdict Header 正确性 |
| `internal/win32/ui_windows_test.go` | 通过菜单命令与关闭按钮退出 |

### 11.2 Android 测试

| 文件 | 覆盖重点 |
| --- | --- |
| `FuzzyT9Test.kt` | T9 音节映射、模糊展开、`-ong` 简写、简拼模糊 |
| `SmartRecognizerTest.kt` | 算式、人民币大写、OTP 提取、智能邮箱/网址、快捷指令 |
| `AppUpdaterTest.kt` | Android 版本解析、版本比较、选择最新 Release |

### 11.3 测试特点

- 词库测试使用临时目录构造最小词库，验证算法行为而非依赖完整大词库。
- 同步测试覆盖“多手机 → 单电脑”的水位线与 CRDT 合并。
- 更新测试使用 `httptest` 模拟 GitHub API 与下载响应。
- Android 测试为纯 JVM 单元测试，不依赖设备。

---

## 12. 维护与扩展指南

### 12.1 新增词库

- 内置词库：替换 `data/wubi86.txt` / `pinyin.txt` / `english.txt` 后重新构建。
- 用户扩展词库：通过 `qinshu-cli -import-kind ...` 或 `:import` 导入，写入 `*_extra.txt`。
- 自定义短语：编辑 `phrases.txt`，右键“重新加载词库”。

### 12.2 新增模糊音规则

1. 在 `internal/fuzzy/fuzzy.go` 的 `FuzzyInitialPairs` 或 `FuzzyFinalPairs` 增加规则。
2. 在 `config.DefaultFuzzyRules()` 增加默认值。
3. 在 `internal/win32/ui_windows.go` 的 `fuzzyMenuItems` 增加菜单项。
4. 同步 Android：
   - `FuzzyPinyin.kt` 的 `initialPairs` / `finalPairs` / `defaultFuzzyRules`。
   - `SettingsActivity.kt` 的 `fuzzyRuleLabels`。
5. 增加单元测试。

### 12.3 新增快捷指令

- 桌面：`internal/engine/engine.go` 的 `queryQuickCommands`。
- Android：`SmartRecognizer.queryQuickCommands`。
- 注意两端的 `Hint`、`Source` 与分值保持一致，便于同步测试。

### 12.4 修改候选排序

优先调整 `internal/dict` 中的基准分与 `engine` 的合并顺序，而不是在 UI 层排序。调整后至少验证：

- 五笔四码自动上屏是否仍正确。
- 混输模式拼音前缀是否会被误截断。
- 用户词频是否仍能反超内置高频词。
- 整句 DP 是否仍偏向长词与常用搭配。

### 12.5 修改 `qdict` 格式

1. 更新 `cmd/dictbuild` 的 Header 与记录布局，并递增版本号。
2. 同步更新 `QDictReader` 的偏移解析与版本校验。
3. 更新 `cmd/dictbuild/main_test.go`。
4. 重新生成 `android/app/src/main/assets/qinshu.qdict` 并跑 Android 单元测试。

### 12.6 版本发布清单

- 更新 `internal/config/config.go` 的 `AppVersion`。
- 更新 Android `versionName`（或由 CI 环境变量注入）。
- 更新 README 版本记录与安装包文件名。
- 运行 `go test ./...` 与 Android 单元测试。
- 打 tag：桌面 `vX.Y.Z`，Android `android-vX.Y.Z`。
- 确认 CI 生成安装包、ZIP、Portable EXE、APK 与 SHA-256。

---

## 13. 附录

### 13.1 关键常量速查

| 常量 | 值 | 位置 |
| --- | --- | --- |
| 桌面版本 | `2.0.11` | `internal/config/config.go` |
| 默认同步 HTTP 端口 | `47891` | `internal/config`、`internal/lansync` |
| 默认发现 UDP 端口 | `47890` | `internal/lansync` |
| 命名管道 | `\\.\pipe\QinShuIME` | `tsf/guids.h`、`internal/win32/pipe_windows.go` |
| 本地单实例互斥 | `Local\QinShuIME_SingleInstance_Mutex` | `internal/win32/win32_windows.go` |
| 用户词频上限 | `15000` | 桌面与 Android |
| 配置防抖 | `800ms` | `internal/config` |
| 用户词频防抖 | `1200ms` | `internal/dict` |
| 增量日志压缩阈值 | `6000` 条 | `internal/dict/sync_delta.go` |
| 同步请求体上限 | `4 MiB` | `internal/lansync` |
| 签名时间窗 | `±180s` | `internal/lansync` |
| 安装包最小体积 | `64 KiB` | `internal/updater` |
| Android APK 最小体积 | `1 MB` | `android/.../AppUpdater.kt` |
| qdict Magic / 版本 | `QDCT` / `1` | `cmd/dictbuild`、`QDictReader` |

### 13.2 命名管道协议速查

| 方向 | 报文 | 说明 |
| --- | --- | --- |
| DLL → Go | `K <vk> <ch_hex> <ctrl> <alt> <shift> <x> <y>\n` | 按键事件 |
| DLL → Go | `S <x> <y>\n` | Shift 单击 |
| DLL → Go | `F 0\n` / `F 1\n` | 焦点丢失/获得 |
| Go → DLL | `P\n` | 放行 |
| Go → DLL | `E\n` | 吞键 |
| Go → DLL | `C <hex UTF-8>\n` | 上屏文本 |

### 13.3 HTTP API 速查

| 接口 | 方法 | 鉴权 | 说明 |
| --- | --- | --- | --- |
| `/api/sync/peek` | GET | `X-QinShu-Ts` + `X-QinShu-Sig` | 增量预检 |
| `/api/sync/delta` | POST | 同上，签名包含 body | 双向增量交换 |
| UDP 47890 | UDP | GroupHash 匹配 | 局域网发现应答 |

### 13.4 术语表

| 术语 | 含义 |
| --- | --- |
| TSF | Windows Text Services Framework，Windows 原生输入法框架 |
| TIP | Text Input Processor，TSF 输入法组件 |
| AppContainer | Windows UWP/沙箱进程的隔离容器 |
| 简拼 | 只输入每个音节的声母或首字母 |
| 整句 DP | 用动态规划把连续拼音切分为多词并组合成句 |
| Beam DP | 每个位置只保留 Top-K 状态的动态规划 |
| bigram | 相邻两个词的搭配关系，用于联想与排序 |
| CRDT | 无冲突复制数据类型，本项目中用 max(bonus) + LWW 墓碑实现 |
| LWW | Last-Write-Wins，按时间戳决定最终值 |
| qdict | Android 端只读二进制词库格式 |
| 水位线 | 双端同步时记录的已同步序号 |

---

> 本文档由仓库源码静态分析生成。若后续修改了核心常量、协议或数据格式，请同步更新对应章节。
