# FishSend 协议 v1（FS1）

目标：局域网内把 TCP 链路吃满，海量小文件零往返流水线，大文件多连接条带化并行，支持断点续传。
所有整数一律小端（LE）。默认数据端口 TCP 42990；发现协议 UDP 组播 239.255.42.99:42991。

## 1. 会话与通道（lane）

发送端向接收端建立 N 条 TCP 连接（默认 4，可 1–16），每条连接称为一个 lane。
每条 lane 先发 32 字节固定握手头 + 变长设备名：

```
magic[4]      = "FSH1"
ver           u16 = 1
laneIdx       u16
laneCount     u16
flags         u32   bit0=每块CRC32C bit1=整文件xxhash64 bit2=允许续传
sessionID[16]       发送端随机生成，同一会话所有 lane 相同
nameLen       u16
name[nameLen]       UTF-8 设备名
```

接收端对每条 lane 回 24 字节：

```
magic[4]   = "FSA1"
ver        u16 = 1
status     u16   0=OK 1=busy 2=拒绝
flags      u32   协商后的 flags（接收端可关掉 bit1）
chunkSize  u32   大文件分块大小（发送端不得超过）
maxInline  u32   小文件内联上限
recvLanes  u32   接收端确认的 lane 数
```

握手后 lane0 发 MANIFEST，收到 MANIFEST_ACK 之前任何 lane 不得发数据。
TCP 选项：TCP_NODELAY=1，SO_SNDBUF/SO_RCVBUF=4MB。

### 1.1 多轨（一条会话跨多条物理链路）

**协议本身不需要任何改动**，这一点是设计时依赖的关键性质：

- 会话归属**只看 `sessionID`，不看源 IP**。接收端 `sessions` 是 `sessionID → session` 的映射，
  每条连接进来就 `go handleLane(c)`，只要握手里的 sessionID 相同就并入同一会话。
- 因此 `laneCount` 条连接可以从**不同源地址、不同网卡、不同物理链路**进来，接收端无感知。
- `laneIdx` 只是编号，不要求单调、不要求从 0 连续 —— 某条链路连不上时跳号没有任何影响。

发送端据此把 lane 轮转分配到地址列表（`addrs[i % len(addrs)]`），再按「谁空闲派给谁」
动态派发数据块。快的链路（USB）自然被派到更多块，总吞吐接近各链路之和而不是最慢链路。

实际可用的链路来源：
| 链路 | 地址形态 | 建立方式 |
|---|---|---|
| WiFi（某一网卡的 IP） | `10.x.x.x:42990` | 发现协议 announce 里的源 IP |
| 手机双 WLAN（2.4G + 5G） | 两个不同 IP | 手机厂商的双 WLAN 功能，两条路径各 announce 一次 |
| USB 数据线 | `127.0.0.1:<本地端口>` | `adb forward tcp:<local> tcp:42990` |

发现协议侧：接收端对**每块网卡各 announce 一次**，发送端按 `deviceID` 归并并**保留全部 IP**
（`Peer.IPs`），这是多轨能拿到各链路地址的前提 —— 早期实现用后到的 IP 覆盖前一个，
导致第二块网卡的地址丢失，多轨只剩单轨。

#### 1.1.1 每块网卡对应一条链路，但链路「跳数」决定它的真实带宽

多轨的总吞吐≈各链路之和，前提是**每条链路都还没被拓扑吃掉一半**。同一块 WiFi 网卡，
在同一套代码下有 3 倍差距：

| WiFi 轨拓扑 | 实测吞吐 |
|---|---|
| 一跳：设备自己开热点，对端直连（802.11ax / Ch161 / 1201 Mbps） | **100.2~103.5 MB/s**（裸 TCP 单流对照 96.6 MB/s） |
| 两跳：两端都连同一个第三方热点（如手机热点），中间设备半双工转发 | **34.4 MB/s** |

两跳时每个字节要过两次空口、中间设备半双工转发，空口占用翻倍。因此：

- `laneCount` 只影响**派发粒度**，不影响链路本身能跑多宽。8→16 通道吞吐持平，只说明软件侧
  没有余量了，**不能据此推断链路上限**。
- 双轨实测：两跳 WiFi + USB = 232.6 MB/s；一跳 5G + USB = **298.4（lanes 8）/ 305~315（lanes 12）MB/s**，
  与 `USB 单轨 206.7 + WiFi 单轨 103.5 = 310.2` 的线性加和吻合。
- 结论：**协议层无需区分跳数，但部署时必须把 WiFi 轨压到一跳**，否则多轨拿不到叠加收益。

#### 1.1.2 关于「2.4G + 5G 双频同时传」的边界

一张 WiFi 网卡在同一时刻只能驻留一个信道，且普通 App 无法自行建立第二条 STA 连接，
所以**双频并发不是本协议或应用层能单方面实现的**。它依赖手机厂商的双 WLAN / DBS 能力
（系统开启后给出两个 IP，各 announce 一次），此时上表的「手机双 WLAN」一行才能成立。

协议对此的适配点是「同设备多 IP 全部保留 + lane 可来自任意源地址」，**只要系统给出两个 IP，
本协议不做任何改动即可吃满两条链路**。应用层能自主实现、且已验证有效的组合是
**WiFi + USB 双轨**。

## 2. 帧格式

8 字节帧头 + 载荷：

```
type       u8
flags      u8
reserved   u16
payloadLen u32
payload[payloadLen]
```

| type | 名称 | 方向 | 载荷 |
|---|---|---|---|
| 1 | MANIFEST | S→R (lane0) | JSON 清单 |
| 2 | MANIFEST_ACK | R→S (lane0) | JSON 应答+续传状态 |
| 3 | FILE_DATA | S→R 任意lane | 28字节数据头+原始字节 |
| 4 | FILE_HASH | S→R 任意lane | fileID u64 + xxhash64 u64 |
| 5 | FILE_ERR | R→S | fileID u64 + code u32 + msg |
| 6 | SESSION_DONE | S→R (lane0) | fileCount u64 + totalBytes u64 |
| 7 | SESSION_ACK | R→S (lane0) | JSON 统计 |
| 8 | ERROR | 双向 | JSON {code,msg}，会话中止 |
| 9/10 | PING/PONG | 双向 | 空 |

FILE_DATA 数据头（28B）：

```
fileID  u64
offset  u64     小文件=0；大文件=块偏移
dataLen u32
crc32c  u32     Castagnoli，覆盖本块内容（flags bit0 关则为0）
dflags  u32     bit0=该文件最后一块
```

小文件（size ≤ maxInline，默认 1MB）：单帧携带整个文件，dflags bit0=1，无 FILE_HASH（除非 bit1 开）。
大文件：按 chunkSize（默认 2MB）切块，轮转条带化到所有 lane；每块独立 CRC，乱序落盘（WriteAt）。

## 3. MANIFEST JSON

```json
{
  "session": "hex16",
  "rootName": "照片备份",        // 发送文件夹时为文件夹名；散文件为 ""
  "files": [
    {"id": 1, "path": "a/b.jpg", "size": 123, "mtime": 1700000000, "dir": false}
  ],
  "totalSize": 0, "fileCount": 0
}
```

MANIFEST_ACK JSON：

```json
{
  "accept": true, "reason": "",
  "chunkSize": 2097152, "maxInline": 1048576,
  "done": [3, 7],                       // 已完整存在、直接跳过的文件 id
  "partial": [{"id": 9, "bitmap": "base64"}]  // 部分接收文件的块位图（1=已有）
}
```

续传：接收端为每个未完成文件保存 `<name>.part` 数据 + `<name>.part.json` 状态
（size/chunkSize/bitmap/mtime）。完成后 rename 去掉 .part 并删状态文件。
重发时 MANIFEST_ACK 报告 done/partial，发送端只补发缺失块。

## 4. 零往返流水线（小文件极速的关键）

- 发送端把小文件按 ≤256 个或 ≤1MB 聚合成批，一次 writev 发出；**不等待任何 per-file ACK**。
- 接收端 lane 读 goroutine 解析帧，把写盘任务丢进有界 worker 池（小文件池/大文件池），
  队列满则阻塞读 → TCP 反压自然节流。
- 只有会话结束一次 SESSION_DONE/SESSION_ACK 往返。错误才发 FILE_ERR/ERROR 中止。

## 5. 完整性与性能开关

- 每块 CRC32C 默认开，可用握手 flags 的 bit0 关闭（发送端 `-no-crc` / GUI 极速模式）。
  **在 Android 上它是纯 CPU 成本**：`java.util.zip.CRC32C` 在 ART 上没有 intrinsic 硬件加速，
  实测接收端每 MB 消耗 6.16ms CPU（关闭后 2.06ms），单核打满只能到 ~180 MB/s。
  这是接收端的硬顶，也是多轨要先过的关：不开 `-no-crc` 时双轨停在 216.5 MB/s（平板 CPU 48%），
  关掉后同样两条链路能到 **305~315 MB/s**。也就是说多轨一旦把链路叠起来，
  瓶颈会从链路墙转成 CPU 墙，`-no-crc` 是上 300 MB/s 的前提条件。
  TCP 本身有校验和，这块 CRC 防的是自身代码 bug。
- 整文件 xxhash64 默认关（"严格校验"开关）：开启时接收端完成后重读文件校验。
- 无 TLS（局域网明文，文档明示）；接收端默认自动接受同网段会话，UI 有通知。

### 5.1 大文件块写入必须用位置写

接收端把大文件块写到 `offset` 时必须用**带位置参数**的写：
Go 用 `file.WriteAt(buf, offset)`，Android/Kotlin 用 `FileChannel.write(ByteBuffer, position)`。

**不要**用 `RandomAccessFile.seek(offset)` 再 `write(...)` —— 这两句共用同一个文件指针，
不是原子操作。多 lane 并发时 A 的 seek 会被 B 的 seek 顶掉，A 的数据就落到 B 的偏移上，
结果是文件大小和内容双双错乱。这个 bug 曾长期潜伏，因为测试文件是全字节填充的、
每个 chunk 内容相同，写串位也校验不出来；换成随机内容立刻暴露。
**正确性回归测试必须用随机内容而非重复填充。**

## 6. 发现协议

UDP 组播 239.255.42.99:42991，每 2s  announce JSON：
`{name, type:"win"|"android", port, id, ver, busy}`；退出时发 bye。
同时监听单播探测 `{probe:true}` 并应答。组播被路由/AP 隔离屏蔽时用手动 IP 直连。