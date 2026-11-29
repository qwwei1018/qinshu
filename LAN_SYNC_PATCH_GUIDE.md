# Qin书输入法 局域网每日增量自动同步改造说明（去 WebDAV 版）

本补丁包可直接解压覆盖至你的 `Qin书` 仓库根目录（Windows 11 桌面端 + Android 手机端双端同步生效，零第三方依赖）。

## 1. 架构与触发规则（1 电脑 + 多手机）

- **Win11 桌面端（被动服务端）**：随 `Qin书.exe` 启动，仅被动挂起 `TCP 47891`（HTTP 增量同步）与 `UDP 47890`（单包局域网发现应答）。**不主动扫描、不定时广播，空闲时 0% CPU 休眠**，并为每台安卓手机分别维护独立水位线（`lan_sync_peers.json`），天然支持多台手机词频在电脑端星型汇聚。
- **Android 手机端（零监听主动端）**：不开放任何监听端口、不启前台保活服务，0 额外常驻内存。每天首次在 Wi-Fi 下唤起键盘（`onStartInputView`）时触发一次异步预检：
  1. **三段式智能门控（成功锁全天 + 切网重置 + 退避重试）**：只有真正连上电脑完成检查/同步后才写入 `lanLastSuccessDate = YYYY-MM-DD` 锁死全天；若未找到电脑（如在家或刚到公司电脑未开机），按当前 Wi-Fi 的 `networkHandle` 做 15 分钟 → 60 分钟退避重试（单网每日最多 3 次），且一旦切换到新 Wi-Fi（如家 → 公司）立即重置冷却重新查找（零定位权限）。
  2. **先预检、有增量才拷贝**：先请求 `GET /api/sync/peek`（约 120 字节），仅当任意一端存在新词频或短语变更时，才发起 `POST /api/sync/delta` 一次性完成双向增量交换。
  3. **无冲突合并**：词频 `bonus` 取 `max(local, remote)`（封顶 `15000`），置顶与删除按时间戳 LWW 合并，自定义短语（`phrases.txt` / `custom_phrases`）按 `(abbr, content)` 去重并集，同时保护桌面端 `wubi` 五笔词频不被安卓端改动。

## 2. 补丁包文件清单

| 路径 | 变更类型 | 说明 |
| :--- | :--- | :--- |
| `internal/config/config.go` | 修改 | 新增 `lan_sync_enabled`、`lan_sync_port`（默认 `47891`）、`lan_sync_pin`（首次自动生成 6 位配对码） |
| `internal/dict/dict.go` | 修改 | 在选词调频与新增短语时记录增量序号，启动时加载 `sync_oplog.jsonl` |
| `internal/dict/sync_delta.go` | 新增 | 增量操作日志（`sync_oplog.jsonl`）读写、定期压缩、快照导出与 CRDT 双向合并 |
| `internal/lansync/server.go` | 新增 | 被动 HTTP (`/api/sync/peek`、`/api/sync/delta`) + UDP `47890` 发现应答 + HMAC-SHA256 验签 |
| `internal/lansync/server_test.go` | 新增 | 覆盖首轮全量握手、增量跳过、多手机星型汇聚与五笔保护的单元测试 |
| `cmd/qinshu/main_windows.go` | 修改 | 启动时拉起 `lansync.Start(...)`，退出前优雅释放端口并刷盘 |
| `安装_Qin书TSF.bat` | 修改 | 自动添加 Windows 防火墙专用网络（Private）TCP `47891` / UDP `47890` 放行规则 |
| `android/.../AndroidManifest.xml` | 修改 | 新增 `ACCESS_NETWORK_STATE` 权限，仅在 Wi-Fi / 有线局域网下触发检查 |
| `android/.../config/PrefsManager.kt` | 修改 | 移除 WebDAV 字段，新增配对码、缓存电脑 IP、每日门控日期与同步水位线 |
| `android/.../engine/UserDictStore.kt` | 修改 | SQLite 升级至 v2（无损迁移），增加 `rev`/`deleted`/`sync_meta` 及增量导出/合并 |
| `android/.../smart/LanSyncManager.kt` | 新增 | 零监听、每日单次门控的局域网增量同步器（替代原 `WebDavSyncManager.kt`） |
| `android/.../QinShuImeService.kt` | 修改 | 在 `onStartInputView()` 中调用非阻塞每日单次预检 |
| `android/.../SettingsActivity.kt` | 修改 | 替换 WebDAV 表单为「局域网每日自动增量同步」开关、6 位配对码、状态与手动同步按钮 |

## 3. 覆盖集成与首次配对步骤

1. **解压覆盖**：将 `QinShu-IME-LanSync-Patch.zip` 解压覆盖到 `Qin书` 仓库根目录，并手动删除旧的 `android/app/src/main/java/com/qinshu/ime/smart/WebDavSyncManager.kt`。
2. **验证与编译桌面端**：
   ```powershell
   go test -v ./internal/dict ./internal/lansync
   go build -ldflags="-H windowsgui -s -w" -o "Qin书.exe" ./cmd/qinshu
   ```
   然后以管理员身份运行一次 `安装_Qin书TSF.bat`（更新程序并放行专用网络防火墙规则）。
3. **查看电脑端 6 位配对码**：启动一次 `Qin书.exe` 后，打开用户数据目录下的 `config.json`（通常在 `%APPDATA%\QinShu\config.json` 或程序目录 `data\config.json`），查看自动生成的 `"lan_sync_pin"`（例如 `"839204"`，也可手动改成自己好记的 6 位数字并重启 `Qin书.exe`）。
4. **打包并配置安卓端**：推送代码触发 GitHub Actions 编译新 APK 安装到手机，打开「Qin书输入法设置」→ 在「局域网每日自动增量同步」中填入电脑的 **6 位配对码**（电脑 IP 可留空自动发现，也可填固定内网 IP 跳过广播），点击一次「保存配对码并立即手动同步一次」完成首轮全量对齐。之后每天连着 Wi-Fi 打字时会自动静默检查一次。
