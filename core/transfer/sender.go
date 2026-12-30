package transfer

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cespare/xxhash/v2"

	"fishsend/core/proto"
)

type SendOptions struct {
	Lanes      int
	ChunkSize  int
	MaxInline  int64
	StrictHash bool
	// NoCRC 关闭逐块 CRC32C 校验。默认是开着的（防软件 bug 导致静默损坏）。
	// 传输层本身有 TCP 校验和，USB 走 adb 转发也有校验，所以 CRC 并不防线路错误，
	// 只防我们自己代码写错。实测它在接收端（平板上 Java 版 CRC32C，无硬件加速）
	// 是纯 CPU 成本：接收端每 MB 要花 5~6ms CPU，单核打满只能到 ~180MB/s，
	// 双轨就卡在这里而不是链路上。追求极限速度时打开它。
	NoCRC bool
	// NoMTime 让接收端不要保留文件的修改时间。
	// 实测保留 mtime 要 75µs/文件，2 万小文件就是 0.7~1.6 秒；
	// 追求极限速度时打开它，接收端会完全跳过时间戳系统调用。
	NoMTime    bool
	DeviceName string
	Timeout    time.Duration // dial/handshake timeout
}

func (o *SendOptions) fill() {
	if o.Lanes <= 0 {
		o.Lanes = 4
	}
	if o.Lanes > 16 {
		o.Lanes = 16
	}
	if o.ChunkSize <= 0 {
		o.ChunkSize = proto.DefaultChunk
	}
	if o.MaxInline <= 0 {
		o.MaxInline = proto.DefaultInline
	}
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Second
	}
	if o.DeviceName == "" {
		o.DeviceName = "fishsend"
	}
}

type Stats struct {
	Phase      string  `json:"phase"`
	TotalBytes int64   `json:"totalBytes"`
	SentBytes  int64   `json:"sentBytes"`
	TotalFiles int     `json:"totalFiles"`
	DoneFiles  int     `json:"doneFiles"`
	SpeedBps   float64 `json:"speedBps"`
	// USBSpeedBps / WiFiSpeedBps 是按链路类型拆开后的瞬时速度：
	// 连接地址是回环（127.0.0.1，adb forward/reverse 隧道）算 USB，其余算 WiFi。
	USBSpeedBps  float64 `json:"usbSpeedBps"`
	WiFiSpeedBps float64 `json:"wifiSpeedBps"`
	// WiFi24SpeedBps / WiFi5SpeedBps 再把 WiFi 总速度按 2.4G / 5G 频段拆开。
	WiFi24SpeedBps float64 `json:"wifi24SpeedBps"`
	WiFi5SpeedBps  float64 `json:"wifi5SpeedBps"`
	ElapsedMs      int64   `json:"elapsedMs"`
	Peer           string  `json:"peer"`
}

type Result struct {
	Files   int           `json:"files"`
	Bytes   int64         `json:"bytes"`     // 这一批文件的总大小
	Wire    int64         `json:"wireBytes"` // 本次真正发出去的字节（续传时小于 Bytes）
	Elapsed time.Duration `json:"elapsedNs"`
	AvgMBps float64       `json:"avgMBps"` // 按 Wire 算，续传时才不会虚高
	Skipped int           `json:"skipped"` // resume: already present on receiver
}

type batchFile struct {
	it Item
	id uint64
}

type sendTask struct {
	batch   []batchFile // small files, read+framed by worker
	it      *Item       // large file chunk
	offset  int64
	length  int
	last    bool // last chunk of the large file
	fileIdx int
}

type lane struct {
	conn  net.Conn
	wmu   sync.Mutex
	tasks chan sendTask
	wjobs chan writeJob // reader → writer 流水线（见 workers 段）
	isUSB bool          // 连的是 127.0.0.1 的 adb 隧道
	band  string        // usb / 24 / 5 / wifi（未知频段）
}

// writeJob 是 reader 预读、组帧后交给 writer 的一块待写数据。
type writeJob struct {
	data       []byte // 要写入 socket 的帧（小文件批可能包含多帧）
	buf        []byte // 对应的池化缓冲，写完后归还；nil 表示不归还
	nBytes     int64  // 本次写出的数据字节，用于统计
	batchFiles int    // >0 表示小文件批：完成文件数
	fileIdx    int    // 大文件块所属文件下标；批任务为 -1
	item       *Item
}

func (l *lane) write(b []byte) error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	_, err := l.conn.Write(b)
	return err
}

// Send transfers items to a single addr (host:port). Progress is called ~5x/sec.
//
// 单通道版本，等价于 SendMulti 只给一个地址。保留它是因为绝大多数调用方
// （测试、命令行、单网卡场景）只需要一个目标。
func Send(ctx context.Context, addr string, rootName string, items []Item, totalSize int64, opts SendOptions, progress func(Stats)) (*Result, error) {
	return SendMulti(ctx, []string{addr}, rootName, items, totalSize, opts, progress)
}

// SendMulti 通过一条或多条通道同时发送同一批文件（多轨 / multi-channel）。
//
// addrs 里的每个地址都是**同一台接收端设备的另一个网卡地址**：手机的 2.4G
// 与 5G 各有一个 IP，USB 线经 adb forward 又多一个 127.0.0.1:port。opts.Lanes
// 条 lane 按轮转分摊到这些地址上，于是同一个文件的不同 chunk 同时从不同
// 链路出去，总吞吐约为各链路之和（而不是被最慢的一条卡住）。
//
// 协议不用改：接收端按 Handshake 里的 SessionID 归并会话，从不看 lane 是从
// 哪个源 IP 连来的（receiver.go 的 sessions 只按 SessionID 记账），所以不同
// 网卡来的连接天然会并进同一个会话。
//
// 连不上某一条通道时，只要还剩至少一条 lane 成功就继续发 —— 多通道的意义
// 就是某条链路可能不可用（5G 信号差、USB 没插稳）。只有全军覆没才报错。
func SendMulti(ctx context.Context, addrs []string, rootName string, items []Item, totalSize int64, opts SendOptions, progress func(Stats)) (*Result, error) {
	if len(addrs) == 0 {
		return nil, fmt.Errorf("connect: no address")
	}
	opts.fill()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	start := time.Now()

	var sessionID [16]byte
	rand.Read(sessionID[:])
	flags := proto.FlagResume
	if !opts.NoCRC {
		flags |= proto.FlagCRC
	}
	if opts.StrictHash {
		flags |= proto.FlagXXHash
	}
	if !opts.NoMTime {
		flags |= proto.FlagKeepMTime
	}

	// ---- connect lanes ----
	// 多轨时按链路类型分配 lane：USB 单流快、但只需要 2~4 条；WiFi 单流慢，
	// 加再多 lane 也不涨。与 Android 端 planLaneEndpoints 保持一致，
	// 避免 3 个端点时轮转只给 USB 1 条 lane（性能直接腰斩）。
	laneTargets := planLaneTargets(addrs, opts.Lanes, totalSize)
	slots := make([]*lane, opts.Lanes)
	acks := make([]*proto.LaneAck, opts.Lanes)
	laneAddr := make([]string, opts.Lanes)
	var dialMu sync.Mutex
	dialErrs := map[string]error{}
	var dwg sync.WaitGroup
	for i := 0; i < opts.Lanes; i++ {
		target := laneTargets[i]
		laneAddr[i] = target
		dwg.Add(1)
		go func(i int, target string) {
			defer dwg.Done()
			d := net.Dialer{Timeout: opts.Timeout}
			c, err := d.DialContext(ctx, "tcp", target)
			if err != nil {
				dialMu.Lock()
				dialErrs[target] = err
				dialMu.Unlock()
				return
			}
			tuneTCP(c)
			hs := proto.Handshake{LaneIdx: uint16(i), LaneCount: uint16(opts.Lanes), Flags: flags, SessionID: sessionID, Name: opts.DeviceName}
			if _, err := c.Write(hs.Marshal(nil)); err != nil {
				dialMu.Lock()
				dialErrs[target] = err
				dialMu.Unlock()
				c.Close()
				return
			}
			var ab [proto.AckSize]byte
			c.SetReadDeadline(time.Now().Add(opts.Timeout))
			if _, err := io.ReadFull(c, ab[:]); err != nil {
				dialMu.Lock()
				dialErrs[target] = err
				dialMu.Unlock()
				c.Close()
				return
			}
			c.SetReadDeadline(time.Time{})
			ack, err := proto.ParseLaneAck(ab[:])
			if err != nil || ack.Status != proto.AckOK {
				if err == nil {
					err = fmt.Errorf("receiver rejected lane (status %d)", ack.Status)
				}
				dialMu.Lock()
				dialErrs[target] = err
				dialMu.Unlock()
				c.Close()
				return
			}
			acks[i] = ack
			usb := isLoopbackHost(target)
			band := "usb"
			if !usb {
				band = wifiBandForLocal(c.LocalAddr().String())
			}
			slots[i] = &lane{conn: c, tasks: make(chan sendTask), isUSB: usb, band: band}
		}(i, target)
	}
	dwg.Wait()

	// 收紧成只含成功 lane 的列表。多轨下某条链路不可用（5G 信号差、USB 没插稳、
	// 网卡没起）不该让整次传输失败 —— 剩下几条照样发，只是没那么快。
	lanes := make([]*lane, 0, opts.Lanes)
	var usedAddrs []string
	seenAddr := map[string]bool{}
	for i, l := range slots {
		if l == nil {
			continue
		}
		lanes = append(lanes, l)
		if !seenAddr[laneAddr[i]] {
			seenAddr[laneAddr[i]] = true
			usedAddrs = append(usedAddrs, laneAddr[i])
		}
	}
	if len(lanes) == 0 {
		var msg string
		for _, a := range addrs {
			if e, ok := dialErrs[a]; ok {
				msg += fmt.Sprintf("%s: %v; ", a, e)
			}
		}
		return nil, fmt.Errorf("connect: %s", strings.TrimSuffix(msg, "; "))
	}
	// acks 与 lanes 不再一一对应下标，按成功 lane 重建。
	okAcks := make([]*proto.LaneAck, 0, len(lanes))
	for i, l := range slots {
		if l != nil {
			okAcks = append(okAcks, acks[i])
		}
	}
	acks = okAcks
	defer func() {
		for _, l := range lanes {
			l.conn.Close()
		}
	}()
	// 进度/结果里显示的对端标签：单通道就是那个地址，多通道用 "+" 连起来，
	// 让界面上一眼看出这次是几条轨在同时跑。
	peerLabel := strings.Join(usedAddrs, " + ")
	// 取消看门狗：WiFi 拥塞时 worker 会卡在 l.write（TCP 缓冲满），wwg.Wait
	// 迟迟回不来，靠它后面的 broadcastCancel 对端要干等十几秒。ctx 一取消
	// 立刻广播 TCANCEL 并关掉所有连接——关连接本身就是叫醒卡死 write 的手段。
	// normalEnd 防止「正常传完 → defer cancel()」被误判成用户取消。
	var normalEnd atomic.Bool
	defer func() { normalEnd.Store(true) }() // 注册在 cancel 之后 → 先于它执行
	go func() {
		<-ctx.Done()
		if normalEnd.Load() {
			return
		}
		// 每条 lane 并发处理：给 100ms 把 12 字节的 TCANCEL 塞进发送缓冲，
		// 塞得进对端立刻收到明确取消；塞不进（TCP 缓冲满 = 最堵的 lane）
		// 直接 Close——FIN 触发对端 2 秒宽限定时器，走同一套取消收尾。
		// 串行 broadcastCancel 在这里是坑：8 条 lane 各卡 2 秒写超时，
		// 对端十几秒里看到的仍是「链路活着」，界面挂着「正在接收」。
		var ewg sync.WaitGroup
		for _, l := range lanes {
			if l == nil {
				continue
			}
			ewg.Add(1)
			go func(l *lane) {
				defer ewg.Done()
				_ = l.conn.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
				_, _ = l.conn.Write(proto.AppendFrame(nil, proto.TCancel, 0, nil))
				l.conn.Close()
			}(l)
		}
		ewg.Wait()
	}()
	// merge negotiated parameters once, after all dials finished (no races)
	for _, ack := range acks {
		// 分块大小必须以「接收端通告的为准」（完全采用，不只是取小）：
		// 接收端用 s.chunk 计算位图下标 ci=offset/s.chunk 和 nChunks。
		// 若发送 1MB、接收按 2MB 记账，收到一半块就会误判收齐、提前 rename 出带零洞的文件。
		if ack.ChunkSize > 0 {
			opts.ChunkSize = int(ack.ChunkSize)
		}
		if ack.MaxInline > 0 && int64(ack.MaxInline) < opts.MaxInline {
			opts.MaxInline = int64(ack.MaxInline)
		}
		flags &= ack.Flags
	}

	// ---- manifest ----
	man := proto.Manifest{Session: hex.EncodeToString(sessionID[:]), RootName: rootName, TotalSize: totalSize}
	for i := range items {
		it := &items[i]
		man.Files = append(man.Files, proto.FileEntry{ID: uint64(i + 1), Path: it.RelPath, Size: it.Size, MTime: it.MTime, Dir: it.IsDir})
	}
	man.FileCount = len(man.Files)
	mb, _ := json.Marshal(&man)

	ackCh := make(chan proto.ManifestAck, 1)
	sessAckCh := make(chan proto.SessionAck, 1)
	var firstErr atomic.Value
	fail := func(err error) {
		if err == nil {
			return
		}
		// ctx 已取消时，worker 的写错误是看门狗关连接引起的次生错误，
		// 别让它污染 firstErr（否则取消会被误报成 error 而不是 canceled）。
		if ctx.Err() != nil {
			return
		}
		firstErr.CompareAndSwap(nil, err)
		cancel()
	}
	// control readers on every lane
	for i, l := range lanes {
		go func(i int, l *lane) {
			var buf []byte
			for {
				typ, _, payload, err := proto.ReadFrame(l.conn, buf)
				if err != nil {
					if ctx.Err() == nil {
						fail(fmt.Errorf("lane%d control: %w", i, err))
					}
					return
				}
				buf = payload
				switch typ {
				case proto.TManifestAck:
					var a proto.ManifestAck
					if json.Unmarshal(payload, &a) == nil {
						select {
						case ackCh <- a:
						default:
						}
					}
				case proto.TSessionAck:
					var a proto.SessionAck
					if json.Unmarshal(payload, &a) == nil {
						select {
						case sessAckCh <- a:
						default:
						}
					}
				case proto.TFileErr:
					if len(payload) >= 12 {
						fail(fmt.Errorf("receiver file error: file=%d code=%d %s", binary.LittleEndian.Uint64(payload[:8]), binary.LittleEndian.Uint32(payload[8:12]), string(payload[12:])))
					}
				case proto.TError:
					var ep proto.ErrPayload
					json.Unmarshal(payload, &ep)
					fail(fmt.Errorf("receiver error %d: %s", ep.Code, ep.Msg))
				}
			}
		}(i, l)
	}
	if err := lanes[0].write(proto.AppendFrame(nil, proto.TManifest, 0, mb)); err != nil {
		return nil, err
	}
	var mack proto.ManifestAck
	select {
	case mack = <-ackCh:
	case <-ctx.Done():
		if e := firstErr.Load(); e != nil {
			return nil, e.(error)
		}
		return nil, ctx.Err()
	case <-time.After(120 * time.Second):
		return nil, fmt.Errorf("manifest ack timeout")
	}
	if !mack.Accept {
		return nil, fmt.Errorf("receiver declined: %s", mack.Reason)
	}
	if mack.ChunkSize > 0 {
		opts.ChunkSize = int(mack.ChunkSize)
	}
	if mack.MaxInline > 0 && int64(mack.MaxInline) < opts.MaxInline {
		opts.MaxInline = int64(mack.MaxInline)
	}
	doneSet := map[uint64]bool{}
	for _, id := range mack.Done {
		doneSet[id] = true
	}
	partial := map[uint64][]byte{}
	for _, p := range mack.Partial {
		partial[p.ID] = p.Bitmap
	}

	// ---- progress reporter ----
	var sentBytes, doneFiles, usbBytes, wifiBytes, wifi24Bytes, wifi5Bytes atomic.Int64
	var skipped int
	for i := range items {
		if !items[i].IsDir && doneSet[uint64(i+1)] {
			skipped++
			// 跳过的文件算「已完成」，但绝不能算进 sentBytes ——
			// 那是本次真正发出去的字节，续传时的吞吐要靠它算。
			doneFiles.Add(1)
		}
	}
	stopProgress := make(chan struct{})
	var progressOnce sync.Once
	stopFn := func() { progressOnce.Do(func() { close(stopProgress) }) }
	defer stopFn()
	if progress != nil {
		go func() {
			t := time.NewTicker(200 * time.Millisecond)
			defer t.Stop()
			var lastBytes, lastUSB, lastWiFi, last24, last5 int64
			var lastT time.Time = start
			for {
				select {
				case <-stopProgress:
					return
				case <-ctx.Done():
					return
				case now := <-t.C:
					sb := sentBytes.Load()
					ub := usbBytes.Load()
					wb := wifiBytes.Load()
					b24 := wifi24Bytes.Load()
					b5 := wifi5Bytes.Load()
					dt := now.Sub(lastT).Seconds()
					speed := float64(sb-lastBytes) / dt
					usbSpeed := float64(ub-lastUSB) / dt
					wifiSpeed := float64(wb-lastWiFi) / dt
					speed24 := float64(b24-last24) / dt
					speed5 := float64(b5-last5) / dt
					lastBytes, lastUSB, lastWiFi, last24, last5, lastT = sb, ub, wb, b24, b5, now
					progress(Stats{Phase: "sending", TotalBytes: totalSize, SentBytes: sb, TotalFiles: len(items), DoneFiles: int(doneFiles.Load()), SpeedBps: speed, USBSpeedBps: usbSpeed, WiFiSpeedBps: wifiSpeed, WiFi24SpeedBps: speed24, WiFi5SpeedBps: speed5, ElapsedMs: now.Sub(start).Milliseconds(), Peer: peerLabel})
				}
			}
		}()
	}

	// ---- large-file bookkeeping for strict hash ----
	type bigState struct {
		remaining int32
		it        *Item
	}
	bigStates := sync.Map{} // fileIdx -> *bigState

	// ---- workers ----
	// ready 是「空闲 lane 登记处」。多轨下各条链路的带宽差可能十几倍（USB 200MB/s
	// vs WiFi 13MB/s），静态轮转会让快的几条早早干完、然后干等慢的 —— 实测双轨
	// 反而比单 USB 慢 7 倍。改成动态派发：worker 取完一个任务就先把通道号塞进
	// ready，dispatcher 从 ready 里拿谁空闲就派给谁，快链路自然多干活，
	// 总吞吐才真正接近各链路之和。
	ready := make(chan int, len(lanes))
	// 每个 worker 每轮只登记自己一次，容量 len(lanes) 保证 ready <- li 永不阻塞。
	// （早先版本还预填了全部 lane 编号，worker 启动后又各塞一次 → 重复登记，
	// dispatcher 拿着 lane 0 的号去派活，lane 0 却卡在 ready <- 0 上等腾位，
	// 两边互等直接死锁。预填必须去掉。）
	var wwg sync.WaitGroup
	for li, l := range lanes {
		wwg.Add(2)
		// 两级流水线：reader 预读文件并组帧，writer 独立把帧写进 socket。
		// 旧实现「读文件 → 算 CRC → conn.Write」在同一个 goroutine 里串行，
		// socket 写阻塞（等接收端或 WiFi 慢）时 CPU 完全闲着；读和写重叠后
		// 单 lane 也能更接近链路上限。所有写都经同一 wjobs 队列，帧顺序不变。
		l.wjobs = make(chan writeJob, 2)
		freeBufs := make(chan []byte, 2)
		bufSize := opts.ChunkSize
		if two := 2 * int(opts.MaxInline); two > bufSize {
			bufSize = two
		}
		bufSize += proto.FrameHdr + proto.FileDataHdr + 4096
		for k := 0; k < 2; k++ {
			freeBufs <- make([]byte, bufSize)
		}

		// writer：该 lane 唯一的 socket 写入者。
		go func(l *lane) {
			defer wwg.Done()
			for {
				select {
				case job, ok := <-l.wjobs:
					if !ok {
						return
					}
					err := l.write(job.data)
					if job.buf != nil {
						select {
						case freeBufs <- job.buf:
						default:
						}
					}
					if err != nil {
						fail(err)
						return
					}
					sentBytes.Add(job.nBytes)
					addBandBytes(l.band, job.nBytes, &usbBytes, &wifiBytes, &wifi24Bytes, &wifi5Bytes)
					if job.batchFiles > 0 {
						doneFiles.Add(int64(job.batchFiles))
						continue
					}
					if job.fileIdx >= 0 {
						if bsv, ok := bigStates.Load(job.fileIdx); ok {
							bs := bsv.(*bigState)
							if atomic.AddInt32(&bs.remaining, -1) == 0 {
								doneFiles.Add(1)
								if flags&proto.FlagXXHash != 0 {
									h, herr := hashFile(job.item.AbsPath)
									if herr != nil {
										fail(herr)
										return
									}
									hp := make([]byte, 16)
									binary.LittleEndian.PutUint64(hp[:8], uint64(job.fileIdx)+1)
									binary.LittleEndian.PutUint64(hp[8:], h)
									if werr := l.write(proto.AppendFrame(nil, proto.TFileHash, 0, hp)); werr != nil {
										fail(werr)
										return
									}
								}
							}
						}
					}
				case <-ctx.Done():
					return
				}
			}
		}(l)

		// reader：登记 ready、领任务、读文件/算 CRC/组帧，把帧交给 writer。
		// 交出去后立刻回到 ready，所以 writer 在写一块的同时 reader 已经能
		// 预读下一块；缓冲只有 2 个，reader 最多领先一块（对慢链路形成背压）。
		go func(li int, l *lane) {
			defer wwg.Done()
			defer close(l.wjobs)
			fhs := map[int]*os.File{}
			defer func() {
				for _, f := range fhs {
					f.Close()
				}
			}()
			for {
				var fullBuf []byte
				select {
				case fullBuf = <-freeBufs:
				case <-ctx.Done():
					return
				}
				select {
				case ready <- li:
				case <-ctx.Done():
					return
				}
				var (
					task sendTask
					ok   bool
				)
				select {
				case task, ok = <-l.tasks:
					if !ok {
						return
					}
				case <-ctx.Done():
					return
				}
				if task.batch != nil {
					// 整批一次写：复用拿到的池化缓冲，逐文件读入后统一写，零 per-file ACK。
					buf := fullBuf[:0]
					var nBytes int64
					jobBuf := fullBuf
					for _, bf := range task.batch {
						// 预留 frame header + file data header + 数据区
						start := len(buf) + proto.FrameHdr + proto.FileDataHdr
						end := start + int(bf.it.Size)
						if cap(buf) < end {
							grown := make([]byte, len(buf), end+int(opts.MaxInline)+4096)
							copy(grown, buf)
							buf = grown
							// fullBuf 的内容已复制走，可以立刻归还给池；原缓冲不再被本任务引用。
							select {
							case freeBufs <- fullBuf:
							default:
							}
							jobBuf = nil
						}
						buf = buf[:end]
						fh, ferr := os.Open(bf.it.AbsPath)
						if ferr != nil {
							fail(ferr)
							return
						}
						n, rerr := io.ReadFull(fh, buf[start:end])
						fh.Close()
						if rerr != nil && rerr != io.ErrUnexpectedEOF && n == 0 {
							fail(rerr)
							return
						}
						data := buf[start : start+n]
						crc := uint32(0)
						if flags&proto.FlagCRC != 0 {
							crc = proto.CRC(data)
						}
						frameStart := start - proto.FrameHdr - proto.FileDataHdr
						buf[frameStart] = proto.TFileData
						buf[frameStart+1] = 0
						buf[frameStart+2] = 0
						buf[frameStart+3] = 0
						binary.LittleEndian.PutUint32(buf[frameStart+4:frameStart+8], uint32(proto.FileDataHdr+n))
						proto.AppendFileDataHdrInto(buf, frameStart+proto.FrameHdr, bf.id, 0, uint32(n), crc, proto.DLast)
						nBytes += int64(n)
					}
					job := writeJob{data: buf, buf: jobBuf, nBytes: nBytes, batchFiles: len(task.batch), fileIdx: -1}
					select {
					case l.wjobs <- job:
					case <-ctx.Done():
						return
					}
					continue
				}
				// large chunk
				it := task.it
				fh := fhs[task.fileIdx]
				if fh == nil {
					var err error
					fh, err = os.Open(it.AbsPath)
					if err != nil {
						fail(err)
						return
					}
					fhs[task.fileIdx] = fh
				}
				data := fullBuf[proto.FrameHdr+proto.FileDataHdr : proto.FrameHdr+proto.FileDataHdr+task.length]
				if _, err := fh.ReadAt(data, task.offset); err != nil && err != io.EOF {
					fail(err)
					return
				}
				crc := uint32(0)
				if flags&proto.FlagCRC != 0 {
					crc = proto.CRC(data)
				}
				dflags := uint32(0)
				if task.last {
					dflags |= proto.DLast
				}
				frame := fullBuf[:proto.FrameHdr+proto.FileDataHdr+task.length]
				frame[0] = proto.TFileData
				frame[1] = 0
				frame[2], frame[3] = 0, 0
				binary.LittleEndian.PutUint32(frame[4:8], uint32(proto.FileDataHdr+task.length))
				proto.AppendFileDataHdr(frame[:proto.FrameHdr], uint64(task.fileIdx)+1, uint64(task.offset), uint32(task.length), crc, dflags)
				job := writeJob{data: frame, buf: fullBuf, nBytes: int64(task.length), fileIdx: task.fileIdx, item: it}
				select {
				case l.wjobs <- job:
				case <-ctx.Done():
					return
				}
			}
		}(li, l)
	}
	// ---- dispatcher ----
	go func() {
		defer func() {
			for _, l := range lanes {
				close(l.tasks)
			}
		}()
		// dispatch 把任务派给当前最闲（最先登记）的 lane，返回 false 表示已被取消。
		// 从 ready 取到的是「刚干完活在等下一个」的通道，所以快的链路被取用的
		// 次数天然更多 —— 这就是动态派发相对静态轮转的全部差别。
		dispatch := func(t sendTask) bool {
			select {
			case li := <-ready:
				select {
				case lanes[li].tasks <- t:
					return true
				case <-ctx.Done():
					return false
				}
			case <-ctx.Done():
				return false
			}
		}
		var batch []batchFile
		var batchBytes int64
		flush := func() {
			if len(batch) == 0 {
				return
			}
			t := sendTask{batch: batch}
			dispatch(t)
			batch, batchBytes = nil, 0
		}
		for i := range items {
			if ctx.Err() != nil {
				return
			}
			it := &items[i]
			id := uint64(i + 1)
			if it.IsDir || doneSet[id] {
				continue
			}
			if it.Size <= opts.MaxInline {
				batch = append(batch, batchFile{it: *it, id: id})
				batchBytes += it.Size
				if len(batch) >= 256 || batchBytes >= opts.MaxInline {
					flush()
				}
				continue
			}
			flush()
			// large file: stripe chunks
			bm := partial[id]
			nChunks := int((it.Size + int64(opts.ChunkSize) - 1) / int64(opts.ChunkSize))
			var toSend int32
			type chunkRef struct {
				off int64
				n   int
			}
			var refs []chunkRef
			for c := 0; c < nChunks; c++ {
				if bm != nil && c/8 < len(bm) && bm[c/8]&(1<<(c%8)) != 0 {
					continue
				}
				off := int64(c) * int64(opts.ChunkSize)
				n := opts.ChunkSize
				if off+int64(n) > it.Size {
					n = int(it.Size - off)
				}
				refs = append(refs, chunkRef{off, n})
				toSend++
			}
			if toSend == 0 {
				doneFiles.Add(1)
				continue
			}
			bigStates.Store(i, &bigState{remaining: toSend, it: it})
			for k, ref := range refs {
				t := sendTask{it: it, offset: ref.off, length: ref.n, last: k == len(refs)-1, fileIdx: i}
				if !dispatch(t) {
					return
				}
			}
		}
		flush()
	}()

	wwg.Wait()
	if e := firstErr.Load(); e != nil {
		broadcastCancel(lanes)
		return nil, e.(error)
	}
	if ctx.Err() != nil {
		// 用户取消或链路异常退出：告诉接收端一声，别让它干等 20 秒读超时。
		// 已传的 .part 位图接收端会照常落盘，下次续传。
		broadcastCancel(lanes)
		return nil, ctx.Err()
	}

	// ---- session done ----
	dp := make([]byte, 16)
	binary.LittleEndian.PutUint64(dp[:8], uint64(len(items)))
	binary.LittleEndian.PutUint64(dp[8:], uint64(totalSize))
	// 结束握手优先走最快的通道（通常 USB）。固定走 lanes[0] 时，若第一条是
	// WiFi，最终的 SessionAck 会排在慢链路上，白白多等几百毫秒到几秒。
	doneLane := lanes[0]
	for _, l := range lanes {
		if l.isUSB {
			doneLane = l
			break
		}
	}
	if err := doneLane.write(proto.AppendFrame(nil, proto.TSessionDone, 0, dp)); err != nil {
		return nil, err
	}
	select {
	case sa := <-sessAckCh:
		if !sa.OK {
			return nil, fmt.Errorf("receiver reported failure: %s", sa.Reason)
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(300 * time.Second):
		return nil, fmt.Errorf("session ack timeout")
	}
	stopFn()
	elapsed := time.Since(start)
	// AvgMBps 要按「真正发出去的字节」算。续传时只有一部分是本次传的，
	// 拿总大小除以耗时会报出 288 MB/s 这种虚高数字（实际链路没这么快）。
	wireBytes := sentBytes.Load()
	res := &Result{
		Files:   len(items),
		Bytes:   totalSize,
		Wire:    wireBytes,
		Elapsed: elapsed,
		AvgMBps: float64(wireBytes) / elapsed.Seconds() / 1e6,
		Skipped: skipped,
	}
	if progress != nil {
		progress(Stats{Phase: "done", TotalBytes: totalSize, SentBytes: totalSize, TotalFiles: len(items), DoneFiles: len(items), ElapsedMs: elapsed.Milliseconds(), Peer: peerLabel})
	}
	return res, nil
}

// planLaneTargets 返回每条 lane 要连的地址。
//
// 默认轮转（addrs[i%len]）；有大文件且同时存在 USB(回环转发) 与 WiFi 地址时，
// 先给 USB 2 条（>=32MB 且 lanes>=8 时 4 条），其余平均分给 WiFi 端点。
// 超过 2 条的 USB lane 对吞吐没有帮助，反而会抢占 WiFi lane 的份额。
func planLaneTargets(addrs []string, lanes int, totalSize int64) []string {
	plan := make([]string, lanes)
	for i := range plan {
		plan[i] = addrs[i%len(addrs)]
	}
	if len(addrs) < 2 || lanes < 4 || totalSize < 16<<20 {
		return plan
	}
	var usbIdx, otherIdx []int
	for i, a := range addrs {
		if isLoopbackHost(a) {
			usbIdx = append(usbIdx, i)
		} else {
			otherIdx = append(otherIdx, i)
		}
	}
	if len(usbIdx) == 0 || len(otherIdx) == 0 {
		return plan
	}
	// 实测（本机限速代理 100MB/s WiFi + 300MB/s USB）：
	// USB 2 lane 约 248MB/s、4 lane 约 295MB/s；WiFi 1 lane 就能跑满 100MB/s。
	// WiFi 分到 4 条以上反而会和 USB 抢接收端/CPU，比 6 lane 还慢。
	// 所以：WiFi 总共最多 2 条（4 lane 时 1 条），其余全部给 USB。
	wifiLanes := 1
	if lanes >= 6 {
		wifiLanes = 2
	}
	// 多个 WiFi 端点（双频）时每个端点至少 1 条，别让某个端点饿死。
	if len(otherIdx) > wifiLanes {
		wifiLanes = len(otherIdx)
	}
	if wifiLanes > lanes-1 {
		wifiLanes = lanes - 1
	}
	usbLanes := lanes - wifiLanes
	for i := 0; i < usbLanes; i++ {
		plan[i] = addrs[usbIdx[i%len(usbIdx)]]
	}
	for i := usbLanes; i < lanes; i++ {
		plan[i] = addrs[otherIdx[(i-usbLanes)%len(otherIdx)]]
	}
	return plan
}

// broadcastCancel 向所有已建立的 lane 发一帧 TCANCEL（best-effort：
// 链路可能已经断了，写失败就忽略）。接收端收到会立刻落盘续传位图并释放会话。
func broadcastCancel(lanes []*lane) {
	fr := proto.AppendFrame(nil, proto.TCancel, 0, nil)
	for _, l := range lanes {
		if l == nil {
			continue
		}
		_ = l.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = l.write(fr)
	}
}

func hashFile(path string) (uint64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	h := xxhash.New()
	buf := make([]byte, 1<<20)
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		return 0, err
	}
	return h.Sum64(), nil
}

func tuneTCP(c net.Conn) {
	tc, ok := c.(*net.TCPConn)
	if !ok {
		return
	}
	tc.SetNoDelay(true)
	tc.SetReadBuffer(proto.SockBuf)
	tc.SetWriteBuffer(proto.SockBuf)
}
