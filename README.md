# YYsend

**局域网多通道文件快传 + 手机应用备份到电脑（Windows + Android）**

YYsend 是一个开源的小工具组合：电脑端（Go + WebView2，单文件 EXE）与安卓端（Kotlin + Jetpack Compose，单个 APK）。既能像多轨快传一样同时利用 **USB + WiFi** 传输文件，也能把手机上的应用与数据通过电脑仓库备份/恢复，而且只需要安装 YYsend 一个 APK，不再需要额外安装其他备份软件。

![PC 电脑备份界面](docs/screenshots/pc-backup-list.png)
![Android 手机端备份进度](docs/screenshots/android-backup-progress.png)

## 直接下载（最新版 v1.5.4）

- Windows 电脑端：[YYsend.exe](https://github.com/emmm00/YYsend/releases/download/v1.5.4/YYsend.exe)
- Android 手机端：[YYsend.apk](https://github.com/emmm00/YYsend/releases/download/v1.5.4/YYsend.apk)
- 使用说明：[YYsend-user-guide.txt](https://github.com/emmm00/YYsend/releases/download/v1.5.4/YYsend-user-guide.txt)

所有版本见 [Releases](https://github.com/emmm00/YYsend/releases)。
## 功能特性

### 文件传输
- 局域网自动发现对端（UDP 组播/广播 + 单播兜底），也可手动填写地址。
- **多轨并发**：WiFi 2.4G / 5G / USB 等多端点同时拆流传输，动态建连、失败自动剔除；USB 线 + `adb reverse` 走 127.0.0.1 回环高速通道。
- **平稳的速度曲线**：发送/接收速度用约 1 秒滑动窗口统计，不再因为大块计数出现「111 MB/s → 0 → 111 MB/s」的锯齿；平均速度与实时速度、曲线一致。
- **两端实时数据一致**：v1.5.3 起新接收端每 150ms 把真实接收字节、完成文件数和 USB/2.4G/5G 分流进度回传给发送端（`FLAG_PROGRESS` + `T_PROGRESS`），发送端实时数字直接采用接收端口径；旧版对端不支持时自动回退发送端本地统计。
- **PC 窗口高 DPI 与缩放**：v1.5.4 起窗口初始/最小尺寸按显示器 DPI 缩放（1280×860 DIP、最小 940×620 DIP），在 150%/200% 缩放的高分屏上不再挤成小窗；无边框窗口支持用鼠标拖动四边/四角调整大小，WebView2 铺满窗口、没有额外白边，最大化自动铺满；窄窗口状态条自动换行。
- 断点续传、CRC32 / XXHash64 校验、大文件多连接条带化并行、海量小文件零往返流水线（协议细节见 [PROTOCOL.md](PROTOCOL.md)）。
- 安卓分享发送：其他 App 分享文件到 YYsend，可随机读的来源直接发送；只有一次性/管道型等不可 seek 的 `content://` 才先落到缓存；45 秒无进展自动中止，避免“第一次卡住、取消后才成功”。
- 安卓接收目录默认 `Download/yysend`（公共下载目录，文件管理器直接可见），首次启动引导授予「所有文件访问」权限。
- **双端 WiFi 速率显示**：电脑端传输页/备份页和手机端顶部都会显示当前 WiFi 频段与链路速率（Mbps）；低于 400 Mbps 时提示可让手机开热点直连（局域网互传不消耗移动流量，手机连着校园网时也可以开热点）。电脑已经连在手机热点上时，手机端会显示「热点直连 · 电脑已连接」，不再用主 WiFi 的速率误报慢速。
- **WiFi Direct 直连（Android↔Android）**：两台安卓设备都连着慢校园网时，低速 WiFi 下会自动搜索并邀请匹配的 YYsend 设备直连（也可点慢速提示里的「P2P 直连」或「WiFi Direct 直连」卡片手动搜索/连接），不经过校园网 AP；发送方连上后自动选中 P2P 虚拟设备，接收方保持 YYsend 打开并接受一次系统邀请即可。
- **USB 直连（C to C，内嵌 ADB Host）**：两台安卓用支持数据的 C to C 线连接，一台当 USB 主机，另一台开启 USB 调试并允许授权后即可直传；主机端自动检测 USB/ADB 设备（无需手动重新检测），没开调试时提示去对方手机开启；连接成功后设备列表出现「xxx（USB 直连）」。USB 是一轨，同时连着 WiFi Direct 时自动组成 USB + P2P 多轨（v1.5.1 起主机通过 ADB 读取对方实际 P2P/wlan 地址；v1.5.2 起 P2P 可用时只保留 USB + P2P，不再同时带更慢的校园网 wlan）。C-to-C 的 USB lane 按检测到的链路速率自适应（v1.5.3）：USB2 占 2 条、其余 6 条给 P2P；USB3.0 对半分；USB3.1/3.2 再给 USB 更多；读不到速率时按 USB2 保守处理。并分别显示 USB、2.4G/5G 速度；卡片会显示 USB 2.0/3.0 链路速率提示。v1.5.2 起卡片新增「切为主机 / 切为从机」按钮（需要 root 写 USB 角色节点），v1.5.3 起自动识别当前 USB 角色、没有 root 的设备只显示当前角色而不再显示切换按钮；切换会短暂断开 USB 1–2 秒，反向发送时先在当前主机端点切为从机，再到另一台点切为主机。接收端支持「停止接收」确认弹窗（保留并停止 / 不保留并停止 / 继续接收），停止时会通知发送端立即中止。

### 电脑备份 / 恢复
- 电脑端内置带 Basic 认证的 WebDAV 仓库；备份直接写入电脑指定目录的 `nbackup/<包名>/<时间戳>/`，不需要手机中转。
- 安卓端备份能力是 **YYsend 原生实现**（`core/BackupServer.kt`），一个 APK 即可：
  - 列出用户安装的应用、图标、版本，并通过 root 统计 **安装包 + 应用数据 + 设备数据 + Android/data + OBB** 的真实大小。
  - 备份应用安装包（含 split APK）、应用数据、设备数据、外部数据（Android/data）、OBB。
  - 恢复时自动重装 APK、解包、修正 uid 属主和 SELinux 上下文。
- **自适应双通道**：大数据按约 64MB 切成多个分片（最多 128 片），每条通道先派一个分片探测速度，之后持续记录实测吞吐，按“预计完成时间”动态分配分片。慢 WiFi 自动只保留探速分片，快 WiFi（如 5G）会自动多分，和 USB 一起跑满；某条通道失败自动换另一条重试。
- 电脑端应用列表显示真实占用大小（悬停可看分类明细），备份/恢复有逐项进度与明细、底部按钮不会被挤出窗口、可一键打开备份文件夹。
- 安卓端与电脑端都有进度显示；安卓端顶部会显示当前备份/恢复应用、当前项、进度条、速度与取消按钮。
- 备份/恢复历史：安卓端持久化保存最近 50 条记录，电脑端备份页时钟按钮可查看；恢复到手机列表里每条备份右侧可直接「删除」（确认后移除电脑上的备份目录，任务进行中会拒绝删除）。
- **多仓库管理**：设置页显示当前仓库文件夹中的仓库数量与图形化卡片，可「＋ 新增仓库」并点击卡片切换当前用于备份和恢复的仓库；非默认仓库支持重命名与删除（删除需确认，备份/恢复进行中会拒绝）。手动在资源管理器里删除当前仓库文件夹后，软件会自动回退到默认仓库并在几秒内刷新列表，不再显示已删除的仓库。
- 电脑端与手机端均为同一个窗口/应用内的双页面（「传输文件」/「电脑备份」），自动检测手机连接，一键完成配置下发。

## 致谢与思路来源

本项目的设计与实现使用了以下开源项目的**思路**，在此致谢：

- **[多轨快传 HybridFileXfer](https://github.com/weixiansen574/HybridFileXfer)**：文件传输采用“同时使用 USB 与 5G / 2.4G WiFi 多通道、多轨并发榨干手机 IO”的思路；本项目的电脑备份数据分片与自适应 USB+WiFi 双通道调度也沿用了这一核心思想。本项目为独立重写实现，未复制其源码。
- **[DataBackup（Android-DataBackup）](https://github.com/XayahSuSuSu/Android-DataBackup)**：备份/恢复流程参考了其通过 root 备份应用 APK 与应用数据、恢复后处理属主/SELinux 等设计思路。当前仓库不包含 DataBackup 的代码或安装包，YYsend 内的备份引擎为原生 Kotlin 实现。
- **[scrcpy-android](https://github.com/feggaa/scrcpy-android)**（MIT License）：Android 端内嵌 ADB Host 的 USB ADB 传输/认证/流多路复用实现参考并适配自其 `adb` 包（`android/app/src/main/java/com/fishsend/adb/` 文件头保留版权说明）。

如果你要使用/分发上述两个项目本身，请分别遵守它们各自的许可证。

## 目录结构

```
.
├─ cmd/fishsend/        Windows 电脑端源码（CLI / HTTP 服务 / WebView2 界面 / 备份仓库与接口）
├─ core/                Go 核心库：协议、发现、多轨传输、USB、WebDAV 备份仓库
├─ android/             Android 端工程（Kotlin + Compose）
│  └─ app/src/main/java/com/fishsend/
│     ├─ core/BackupServer.kt   原生电脑备份引擎（本机 127.0.0.1:42970 控制接口）
│     ├─ transfer/               文件传输协议收发端
│     ├─ discovery/              局域网发现
│     └─ ui/                     Compose 界面
├─ tools/               构建脚本（build-win.ps1 / build-android.ps1）
├─ docs/screenshots/    界面截图
├─ PROTOCOL.md          文件传输协议 v1（FS1）
├─ LICENSE              MIT-NC（MIT 非商业）许可证
└─ VERSION              两端共用的版本号
```

## 构建

### Windows 电脑端
环境要求：Windows 10/11、WebView2 Runtime、Go 1.26+。

```powershell
pwsh -NoProfile -File tools/build-win.ps1
# 产物：dist/YYsend.exe、dist/fishsend.exe
```

脚本优先使用环境变量 `JAVA_HOME` / `GOROOT` / `GOPATH` 等；若使用发行版 Go，请把 `C:\Tools\Go\bin\go.exe` 所在位置加入 PATH 或按脚本内说明调整。

### Android 端
环境要求：JDK 17、Android SDK（compileSdk 35 / build-tools 35）、Gradle 8.9。

```powershell
pwsh -NoProfile -File tools/build-android.ps1
# 产物：dist/YYsend.apk、dist/FishSend.apk
```

脚本会优先读取环境变量 `JAVA_HOME`、`ANDROID_HOME`、`GRADLE_HOME`，缺省回退到脚本里的默认路径；请按本机环境设置。项目未提交 `local.properties`、Gradle 缓存与构建产物。

## 使用说明

> 面向普通用户的完整纯文本操作指南：[docs/使用说明.txt](docs/使用说明.txt)。

1. 电脑运行 `YYsend.exe`，界面有「传输文件」「电脑备份」两个一级页面。
2. 手机安装 `YYsend.apk`；首次启动按提示授予通知、**所有文件访问**权限（用于把接收的文件保存到公共目录 `Download/yysend`）。备份功能需要 root（KernelSU / Magisk / APatch），首次使用需在 root 管理器里给 YYsend 打开超级用户开关。
3. **文件传输**：两端在同一局域网会自动发现；使用 USB 通道时，需要开启手机的 USB 调试并连接到电脑（电脑端会自动建立 `adb reverse` 反向隧道）。
4. **电脑备份**：
   - 电脑端进入「电脑备份」，用 USB 线连接并打开手机上的 YYsend；页面会自动检测手机、下发仓库配置并读取应用列表。
   - 勾选应用后点「备份所选到电脑」；恢复在「恢复到手机」页选择备份批次。
   - 备份文件保存在电脑端「设置」里的保存目录下：`nbackup/<包名>/<时间戳>/`（含 `meta.json` 与按类型拆分的 tar 分片）。
   - 手机端 YYsend 顶部会同步显示当前备份/恢复进度，可查看进度条、速度、当前应用并取消。
   - 备份/恢复历史：备份页右上角时钟图标。

## 数据与安全说明

- **备份内容没有加密**：备份仓库里的应用数据以 tar 分片形式明文保存在电脑上。请妥善保管备份目录，不要上传到公共网盘或分享给他人。
- 本项目不会把任何数据上传到云端；文件传输与电脑备份均只在本地网络 / USB 连接之间进行。
- 当前限制：备份只支持主用户 `user 0`；照片/视频等媒体项暂未备份；恢复时需先将归档下载到 YYsend 缓存，请预留至少与最大单项归档相当的可用空间；旧版 DataBackup 的 restic 仓库不会显示在 YYsend 的备份列表中。
- root 备份/恢复会修改应用及其数据，请确认已了解风险并自行备份重要数据。

## 许可证

本项目采用 **MIT-NC（MIT Non-Commercial，MIT 非商业许可）**，详见 [LICENSE](LICENSE)。
允许个人学习、研究、修改与非商业分发；**禁止任何商业用途**（包括直接销售、付费服务、作为商业产品/服务的一部分等），商业授权请联系作者。

## 免责声明

本项目按“现状”提供，不附带任何明示或默示担保。使用本软件（尤其是 root 备份与恢复）所产生的风险由使用者自行承担；请仅备份/恢复你有权操作的数据。
