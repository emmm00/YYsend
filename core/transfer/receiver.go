package transfer

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cespare/xxhash/v2"

	"fishsend/core/proto"
)

type ReceiveOptions struct {
	Dir        string // destination root
	Port       int    // 0 = random (tests)
	DeviceName string
	ChunkSize  int
	MaxInline  int64
	// OnOffer is called when a sender proposes a transfer. Return false to
	// decline. nil = auto-accept. peer is "ip:port".
	OnOffer func(man *proto.Manifest, peer string) bool
	// OnSessionDone is called after a session finishes (ok or not).
	OnSessionDone func(man *proto.Manifest, ok bool, files int, bytes int64, elapsed time.Duration)
	Progress      func(Stats)
}

func (o *ReceiveOptions) fill() {
	if o.ChunkSize <= 0 {
		o.ChunkSize = proto.DefaultChunk
	}
	if o.MaxInline <= 0 {
		o.MaxInline = proto.DefaultInline
	}
	if o.DeviceName == "" {
		o.DeviceName = "fishsend"
	}
}

type Receiver struct {
	opts ReceiveOptions
	ln   net.Listener
	addr string

	mu       sync.Mutex
	sessions map[[16]byte]*recvSession
}

func NewReceiver(opts ReceiveOptions) *Receiver {
	opts.fill()
	return &Receiver{opts: opts, sessions: map[[16]byte]*recvSession{}}
}

func (r *Receiver) Addr() string { return r.addr }

// Listen binds the TCP port. Call Serve afterwards.
func (r *Receiver) Listen() error {
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", r.opts.Port))
	if err != nil {
		return err
	}
	r.ln = ln
	r.addr = ln.Addr().String()
	return nil
}

// Serve accepts lanes until ctx is cancelled.
func (r *Receiver) Serve(ctx context.Context) error {
	if r.ln == nil {
		if err := r.Listen(); err != nil {
			return err
		}
	}
	go func() {
		<-ctx.Done()
		r.ln.Close()
		r.mu.Lock()
		for _, s := range r.sessions {
			s.persistAll()
			s.closeFiles()
		}
		r.mu.Unlock()
	}()
	for {
		c, err := r.ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go r.handleLane(ctx, c)
	}
}

// ---- per-file state ----

type recvFile struct {
	entry     proto.FileEntry
	finalPath string
	partPath  string
	metaPath  string

	mu         sync.Mutex
	f          *os.File
	bitmap     []byte
	nChunks    int
	gotChunks  int
	chunksDone bool
	hashGot    bool
	hashVal    uint64
	finalized  bool
	failed     bool
	persistAt  int // next chunk count that triggers meta persistence
}

type partMeta struct {
	Size      int64  `json:"size"`
	MTime     int64  `json:"mtime"`
	ChunkSize int    `json:"chunkSize"`
	Bitmap    []byte `json:"bitmap"`
}

// ---- per-session state ----

const (
	// laneIdleTimeout 是一条 lane 在完全没有数据时可以静默多久。
	// 大文件块 2MB、千兆链路上几十毫秒就到一个；20 秒没有半帧说明对端已经没了。
	laneIdleTimeout = 20 * time.Second

	// sessionStaleAfter：整个会话多久没有任何数据就允许被新传输抢占。
	// 光靠「活跃 lane 数 == 0」不够 —— 中间有转发/代理时（比如 adb forward），
	// 发送端进程被杀掉，设备侧的 socket 也不会报错，lane 会一直挂着不退。
	sessionStaleAfter = 10 * time.Second
)

type recvSession struct {
	id       [16]byte
	man      *proto.Manifest
	dir      string
	flags    uint32
	chunk    int
	inline   int64
	peerName string

	files    map[uint64]*recvFile
	expected int // non-dir file count

	recvBytes   atomic.Int64
	usbBytes    atomic.Int64
	wifiBytes   atomic.Int64
	wifi24Bytes atomic.Int64
	wifi5Bytes  atomic.Int64
	doneFiles   atomic.Int64
	errCount    atomic.Int64
	firstErr    atomic.Value

	start        time.Time
	completeCh   chan struct{}
	completeOnce sync.Once
	doneCh       chan struct{} // SESSION_DONE received
	doneOnce     sync.Once
	stopCh       chan struct{} // progress loop exit
	stopOnce     sync.Once

	laneMu sync.Mutex
	lanes  int // live lanes

	// lastActive 是最后一次收到任何帧的单调纳秒时间戳，用来判断会话是否已经僵死。
	lastActive atomic.Int64

	// canceled 标记发送端主动取消（收到 TCANCEL）。Swap 保证多 lane 广播时只处理一次。
	canceled atomic.Bool
}

// touch 记录一次活动（收到帧时调用）。
func (s *recvSession) touch() { s.lastActive.Store(time.Now().UnixNano()) }

// addRecvBytes 按来源链路累计字节，供 progressLoop 分别算 USB / WiFi 速度。
func (s *recvSession) addRecvBytes(band string, n int64) {
	s.recvBytes.Add(n)
	addBandBytes(band, n, &s.usbBytes, &s.wifiBytes, &s.wifi24Bytes, &s.wifi5Bytes)
}

// staleFor 返回会话已经多久没有收到任何数据。
func (s *recvSession) staleFor() time.Duration {
	v := s.lastActive.Load()
	if v == 0 {
		return 0
	}
	return time.Since(time.Unix(0, v))
}

func (s *recvSession) fail(err error) {
	if err != nil {
		s.firstErr.CompareAndSwap(nil, err)
		s.errCount.Add(1)
	}
}

func (s *recvSession) checkComplete() {
	if int(s.doneFiles.Load()) >= s.expected {
		s.completeOnce.Do(func() { close(s.completeCh) })
	}
}

// persistAll flushes resume bitmaps of unfinished large files to disk.
func (s *recvSession) persistAll() {
	s.laneMu.Lock()
	files := make([]*recvFile, 0, len(s.files))
	for _, f := range s.files {
		files = append(files, f)
	}
	s.laneMu.Unlock()
	for _, f := range files {
		f.mu.Lock()
		if !f.finalized && !f.failed && f.bitmap != nil && f.entry.Size > s.inline {
			meta := partMeta{Size: f.entry.Size, MTime: f.entry.MTime, ChunkSize: s.chunk, Bitmap: append([]byte(nil), f.bitmap...)}
			mb, _ := json.Marshal(meta)
			os.WriteFile(f.metaPath, mb, 0o644)
		}
		f.mu.Unlock()
	}
}

// closeFiles releases every open .part handle (Windows locks otherwise).
func (s *recvSession) closeFiles() {
	s.laneMu.Lock()
	files := make([]*recvFile, 0, len(s.files))
	for _, f := range s.files {
		files = append(files, f)
	}
	s.laneMu.Unlock()
	for _, f := range files {
		f.mu.Lock()
		if f.f != nil {
			f.f.Close()
			f.f = nil
		}
		f.mu.Unlock()
	}
}

type recvLane struct {
	conn  net.Conn
	wmu   sync.Mutex
	sess  *recvSession
	isUSB bool // 来源是本机回环（adb reverse/forward 隧道）
	band  string
}

func (l *recvLane) write(b []byte) error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	_, err := l.conn.Write(b)
	return err
}

func (l *recvLane) sendErr(code uint32, msg string) {
	p, _ := json.Marshal(proto.ErrPayload{Code: code, Msg: msg})
	l.write(proto.AppendFrame(nil, proto.TError, 0, p))
}

func (l *recvLane) sendFileErr(fileID uint64, code uint32, msg string) {
	p := make([]byte, 12+len(msg))
	binary.LittleEndian.PutUint64(p[:8], fileID)
	binary.LittleEndian.PutUint32(p[8:12], code)
	copy(p[12:], msg)
	l.write(proto.AppendFrame(nil, proto.TFileErr, 0, p))
}

func (r *Receiver) handleLane(ctx context.Context, c net.Conn) {
	defer c.Close()
	tuneTCP(c)
	c.SetReadDeadline(time.Now().Add(15 * time.Second))
	var hb [proto.HandshakeSize]byte
	if _, err := io.ReadFull(c, hb[:]); err != nil {
		return
	}
	// name is variable-length; read it via a small buffered approach: the
	// handshake parser needs the full buffer, so read nameLen first.
	nameLen := int(binary.LittleEndian.Uint16(hb[30:32]))
	if nameLen < 0 || nameLen > 256 {
		return
	}
	full := make([]byte, proto.HandshakeSize+nameLen)
	copy(full, hb[:])
	if nameLen > 0 {
		if _, err := io.ReadFull(c, full[proto.HandshakeSize:]); err != nil {
			return
		}
	}
	hs, err := proto.ParseHandshake(full)
	if err != nil {
		return
	}
	c.SetReadDeadline(time.Time{})

	r.mu.Lock()
	s := r.sessions[hs.SessionID]
	if s == nil {
		// 清掉可以丢弃的旧会话：
		//   1) 已完成的（completeCh 关闭）
		//   2) 一条 lane 都不剩的（发送端崩了/网断了）——续传状态保存在磁盘上的
		//      .part.json 里，内存会话丢掉不会损失任何进度，反倒是留着会把
		//      立刻重连的续传者挡成 busy。
		for id, old := range r.sessions {
			select {
			case <-old.completeCh:
				old.closeFiles()
				delete(r.sessions, id)
			default:
				old.laneMu.Lock()
				dead := old.lanes == 0
				old.laneMu.Unlock()
				if dead || old.staleFor() > sessionStaleAfter {
					delete(r.sessions, id)
				}
			}
		}
		if len(r.sessions) >= 1 {
			r.mu.Unlock()
			ack := proto.LaneAck{Status: proto.AckBusy, Flags: 0, ChunkSize: uint32(r.opts.ChunkSize), MaxInline: uint32(r.opts.MaxInline)}
			c.Write(ack.Marshal(nil))
			return
		}
		s = &recvSession{
			id: hs.SessionID, flags: hs.Flags & (proto.FlagCRC | proto.FlagXXHash | proto.FlagResume | proto.FlagKeepMTime), chunk: r.opts.ChunkSize, inline: r.opts.MaxInline,
			peerName: hs.Name, files: map[uint64]*recvFile{},
			completeCh: make(chan struct{}), doneCh: make(chan struct{}), stopCh: make(chan struct{}), start: time.Now(),
		}
		r.sessions[hs.SessionID] = s
		if r.opts.Progress != nil {
			go r.progressLoop(s)
		}
	}
	r.mu.Unlock()

	s.laneMu.Lock()
	s.lanes++
	s.laneMu.Unlock()
	defer func() {
		s.laneMu.Lock()
		s.lanes--
		n := s.lanes
		s.laneMu.Unlock()
		if n == 0 {
			// all lanes gone: flush resume state + release file handles now
			// (handles reopen lazily if a sender reconnects within the grace window)
			s.persistAll()
			s.closeFiles()
			// finished sessions are dropped immediately so a new send is never
			// rejected as busy; unfinished ones keep a reconnect grace window
			select {
			case <-s.completeCh:
				r.mu.Lock()
				delete(r.sessions, s.id)
				r.mu.Unlock()
				return
			default:
			}
			// 2 秒（原 30 秒）：发送端取消的看门狗路径会广播 TCANCEL 后立刻关连接，
			// FIN 到达走的就是这个定时器；等 30 秒对方界面才变「已中断」太久了。
			// 续传状态在 persistAll 时就已落盘 .part.json，缩短不影响续传。
			time.AfterFunc(2*time.Second, func() {
				s.laneMu.Lock()
				dead := s.lanes == 0
				s.laneMu.Unlock()
				if dead {
					r.mu.Lock()
					cur, ok := r.sessions[s.id]
					gone := ok && cur == s
					if gone {
						delete(r.sessions, s.id)
					}
					r.mu.Unlock()
					// 宽限期到还没完成、也没收到 TCANCEL（硬断线/进程被杀）：
					// 同样落盘并通知 UI 中断，否则界面永远卡在「接收中」。
					if gone {
						select {
						case <-s.completeCh:
						default:
							if !s.canceled.Swap(true) {
								s.persistAll()
								s.closeFiles()
								s.stopOnce.Do(func() { close(s.stopCh) })
								if r.opts.Progress != nil {
									s.laneMu.Lock()
									var man proto.Manifest
									if s.man != nil {
										man = *s.man
									}
									s.laneMu.Unlock()
									r.opts.Progress(Stats{Phase: "canceled", TotalBytes: man.TotalSize, SentBytes: s.recvBytes.Load(), TotalFiles: man.FileCount, DoneFiles: int(s.doneFiles.Load()), ElapsedMs: time.Since(s.start).Milliseconds(), Peer: s.peerName})
								}
							}
						}
					}
				}
			})
		}
	}()

	ack := proto.LaneAck{Status: proto.AckOK, Flags: s.flags, ChunkSize: uint32(s.chunk), MaxInline: uint32(s.inline), RecvLanes: uint32(hs.LaneCount)}
	if _, err := c.Write(ack.Marshal(nil)); err != nil {
		return
	}

	usbLane := isLoopbackHost(c.RemoteAddr().String())
	band := "usb"
	if !usbLane {
		band = wifiBandForLocal(c.LocalAddr().String())
	}
	l := &recvLane{conn: c, sess: s, isUSB: usbLane, band: band}
	// 关键热路径：裸 TCPConn 每帧要 2 次 read syscall（8B 头 + payload），
	// 2 万小文件就是 4 万次系统调用。bufio 把连续小帧合并成少量大读；
	// 而 payload >= 缓冲区的读（默认 2MB 大文件块）会绕开缓冲直接读，零额外拷贝。
	br := bufio.NewReaderSize(c, 256*1024)
	var buf []byte
	for {
		// 读超时兜底：WiFi 掉线时对端不会发 FIN，read 会永远卡住，lane 也就
		// 永远不退，会话永远显示「占用中」，续传直接被挡成 busy。给每帧读设一个
		// 上限，静默超时就当这条 lane 死了；续传靠磁盘上的 .part.json 恢复。
		_ = c.SetReadDeadline(time.Now().Add(laneIdleTimeout))
		typ, _, payload, err := proto.ReadFrame(br, buf)
		if err != nil {
			return
		}
		s.touch()
		buf = payload
		switch typ {
		case proto.TManifest:
			r.onManifest(l, payload)
		case proto.TFileData:
			r.onFileData(l, payload)
		case proto.TFileHash:
			if len(payload) >= 16 {
				r.onFileHash(l, binary.LittleEndian.Uint64(payload[:8]), binary.LittleEndian.Uint64(payload[8:16]))
			}
		case proto.TSessionDone:
			r.onSessionDone(l)
		case proto.TCancel:
			r.onCancel(l)
			return
		case proto.TPing:
			l.write(proto.AppendFrame(nil, proto.TPong, 0, nil))
		}
		if ctx.Err() != nil {
			return
		}
	}
}

func (r *Receiver) onManifest(l *recvLane, payload []byte) {
	s := l.sess
	var man proto.Manifest
	if err := json.Unmarshal(payload, &man); err != nil {
		l.sendErr(1, "bad manifest")
		return
	}
	s.laneMu.Lock()
	s.man = &man
	root := SanitizeName(man.RootName)
	s.dir = r.opts.Dir
	if root != "" {
		s.dir = filepath.Join(r.opts.Dir, root)
	}
	s.laneMu.Unlock()
	accepted := true
	if r.opts.OnOffer != nil {
		accepted = r.opts.OnOffer(&man, l.conn.RemoteAddr().String())
	}
	if !accepted {
		ack := proto.ManifestAck{Accept: false, Reason: "declined by user"}
		p, _ := json.Marshal(ack)
		l.write(proto.AppendFrame(nil, proto.TManifestAck, 0, p))
		return
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		l.sendErr(2, "mkdir: "+err.Error())
		return
	}
	// ---- 阶段 1：串行校验路径 + 按目录去重建目录（目录数远少于文件数）----
	files := make([]*recvFile, len(man.Files))
	madeDirs := make(map[string]struct{}, 64)
	for i := range man.Files {
		e := &man.Files[i]
		if !SafeRel(e.Path) {
			l.sendErr(3, "unsafe path: "+e.Path)
			return
		}
		final := filepath.Join(s.dir, filepath.FromSlash(e.Path))
		if e.Dir {
			os.MkdirAll(final, 0o755)
			continue
		}
		// 热路径：2 万个小文件通常只落在几十个目录里，按目录去重避免 2 万次 MkdirAll
		parent := filepath.Dir(final)
		if _, ok := madeDirs[parent]; !ok {
			os.MkdirAll(parent, 0o755)
			madeDirs[parent] = struct{}{}
		}
		files[i] = &recvFile{entry: *e, finalPath: final, partPath: final + ".part", metaPath: final + ".part.json"}
	}

	// ---- 阶段 2：并发探测「已存在」与续传位图 ----
	// 串行做 2 万次 os.Stat 要 1.8s 左右，是 manifest 阶段的大头；文件之间互不依赖，直接摊到多核。
	probeFiles(files, s)

	// ---- 阶段 3：按原始顺序建映射与 MANIFEST_ACK ----
	ack := proto.ManifestAck{Accept: true, ChunkSize: uint32(s.chunk), MaxInline: uint32(s.inline)}
	s.laneMu.Lock()
	for _, f := range files {
		if f == nil {
			continue
		}
		s.expected++
		s.files[f.entry.ID] = f
		if f.finalized {
			ack.Done = append(ack.Done, f.entry.ID)
			s.doneFiles.Add(1)
			os.Remove(f.partPath)
			os.Remove(f.metaPath)
			continue
		}
		if f.bitmap != nil {
			ack.Partial = append(ack.Partial, proto.PartialFile{ID: f.entry.ID, Bitmap: f.bitmap})
			r.tryFinalize(l, f) // fully-present .part: rename now (hash may arrive later)
		}
	}
	s.laneMu.Unlock()
	p, _ := json.Marshal(ack)
	l.write(proto.AppendFrame(nil, proto.TManifestAck, 0, p))
	s.checkComplete()
}

// probeFiles 并发探测每个目标文件是否已存在（size+mtime 全等）或已有续传位图。
// 结果写回 recvFile 的 finalized / bitmap / chunksDone 字段。
func probeFiles(files []*recvFile, s *recvSession) {
	resume := s.flags&proto.FlagResume != 0
	inline := s.inline
	chunk := int64(s.chunk)
	// 极速模式不落 mtime，磁盘上的 mtime 是创建时间，永远不等于源文件。
	// 这种情况下只能按 size 判定「已收过」，否则续传会退化成全量重传。
	keepMTime := s.flags&proto.FlagKeepMTime != 0
	workers := runtime.GOMAXPROCS(0) * 2
	if workers > 16 {
		workers = 16
	}
	if workers < 4 {
		workers = 4
	}
	if workers > len(files) {
		workers = len(files)
	}
	var wg sync.WaitGroup
	var next atomic.Int64
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(files) {
					return
				}
				f := files[i]
				if f == nil {
					continue
				}
				// 小文件（内联路径）极速模式不落 mtime，只能比大小（海量小文件重发加速）。
				// 大文件在 tryFinalize 里总是落源 mtime，所以无论极速与否都要求 size+mtime 一致 ——
				// 避免重打包后字节数相同的 APK 被旧文件顶替。
				if fi, err := os.Stat(f.finalPath); err == nil && fi.Size() == f.entry.Size {
					if f.entry.Size <= inline {
						if !keepMTime || fi.ModTime().Unix() == f.entry.MTime {
							f.finalized = true
							continue
						}
					} else if fi.ModTime().Unix() == f.entry.MTime {
						f.finalized = true
						continue
					}
				}
				if f.entry.Size <= inline || !resume {
					continue
				}
				mb, err := os.ReadFile(f.metaPath)
				if err != nil {
					continue
				}
				var meta partMeta
				if json.Unmarshal(mb, &meta) != nil || meta.Size != f.entry.Size || meta.MTime != f.entry.MTime || int64(meta.ChunkSize) != chunk {
					continue
				}
				f.bitmap = meta.Bitmap
				f.nChunks = int((f.entry.Size + chunk - 1) / chunk)
				f.gotChunks = countBits(f.bitmap)
				f.persistAt = (f.gotChunks/128 + 1) * 128
				if f.gotChunks >= f.nChunks {
					f.chunksDone = true
				}
			}
		}()
	}
	wg.Wait()
}

func (r *Receiver) onFileData(l *recvLane, payload []byte) {
	s := l.sess
	if len(payload) < proto.FileDataHdr {
		return
	}
	h := proto.ParseFileDataHdr(payload)
	data := payload[proto.FileDataHdr:]
	if int(h.DataLen) != len(data) {
		l.sendFileErr(h.FileID, 4, "data length mismatch")
		s.fail(fmt.Errorf("length mismatch file %d", h.FileID))
		return
	}
	s.laneMu.Lock()
	f := s.files[h.FileID]
	s.laneMu.Unlock()
	if f == nil {
		l.sendFileErr(h.FileID, 5, "unknown file id")
		return
	}
	if s.flags&proto.FlagCRC != 0 && proto.CRC(data) != h.CRC {
		l.sendFileErr(h.FileID, 6, "crc mismatch")
		s.fail(fmt.Errorf("crc mismatch file %d off %d", h.FileID, h.Offset))
		return
	}
	if h.Offset == 0 && h.DFlags&proto.DLast != 0 && f.entry.Size <= s.inline {
		// small file: single frame, write straight to final path.
		// 热路径：一次 open，写完在同句柄上直接设 mtime，避免 os.WriteFile + os.Chtimes 的二次开关。
		// 发送端发了 FlagKeepMTime 才设：实测这个系统调用要 75µs/文件，2 万小文件就是 0.7~1.6 秒。
		keepMTime := s.flags&proto.FlagKeepMTime != 0
		fh, err := os.OpenFile(f.finalPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err == nil {
			if _, err = fh.Write(data); err == nil {
				if keepMTime {
					setFileTimeOn(fh, time.Unix(f.entry.MTime, 0))
				}
			}
			fh.Close()
		}
		if err != nil {
			l.sendFileErr(h.FileID, 7, err.Error())
			s.fail(err)
			return
		}
		s.addRecvBytes(l.band, int64(len(data)))
		f.mu.Lock()
		f.finalized = true
		f.mu.Unlock()
		s.doneFiles.Add(1)
		s.checkComplete()
		return
	}
	// large file chunk
	f.mu.Lock()
	if f.failed || f.finalized {
		f.mu.Unlock()
		return
	}
	if f.f == nil {
		fh, err := os.OpenFile(f.partPath, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			f.failed = true
			f.mu.Unlock()
			l.sendFileErr(h.FileID, 8, err.Error())
			s.fail(err)
			return
		}
		f.f = fh
		if f.nChunks == 0 {
			f.nChunks = int((f.entry.Size + int64(s.chunk) - 1) / int64(s.chunk))
			f.bitmap = make([]byte, (f.nChunks+7)/8)
			f.persistAt = 128
		}
	}
	fh := f.f
	f.mu.Unlock()
	if _, err := fh.WriteAt(data, int64(h.Offset)); err != nil {
		l.sendFileErr(h.FileID, 9, err.Error())
		s.fail(err)
		return
	}
	s.addRecvBytes(l.band, int64(len(data)))
	ci := int(h.Offset / uint64(s.chunk))
	f.mu.Lock()
	if ci/8 < len(f.bitmap) && f.bitmap[ci/8]&(1<<(ci%8)) == 0 {
		f.bitmap[ci/8] |= 1 << (ci % 8)
		f.gotChunks++
		if f.gotChunks >= f.nChunks {
			f.chunksDone = true
		}
		if f.gotChunks >= f.persistAt {
			f.persistAt += 128
			meta := partMeta{Size: f.entry.Size, MTime: f.entry.MTime, ChunkSize: s.chunk, Bitmap: append([]byte(nil), f.bitmap...)}
			mb, _ := json.Marshal(meta)
			os.WriteFile(f.metaPath, mb, 0o644)
		}
	}
	f.mu.Unlock()
	r.tryFinalize(l, f)
}

func (r *Receiver) onFileHash(l *recvLane, fileID, hash uint64) {
	s := l.sess
	s.laneMu.Lock()
	f := s.files[fileID]
	s.laneMu.Unlock()
	if f == nil {
		return
	}
	f.mu.Lock()
	f.hashGot = true
	f.hashVal = hash
	f.mu.Unlock()
	r.tryFinalize(l, f)
}

func (r *Receiver) tryFinalize(l *recvLane, f *recvFile) {
	s := l.sess
	f.mu.Lock()
	if f.finalized || f.failed || !f.chunksDone {
		f.mu.Unlock()
		return
	}
	if s.flags&proto.FlagXXHash != 0 && !f.hashGot {
		f.mu.Unlock()
		return // hash frame still in flight
	}
	fh := f.f
	f.mu.Unlock()
	if s.flags&proto.FlagXXHash != 0 {
		h := xxhash.New()
		buf := make([]byte, 1<<20)
		if _, err := io.CopyBuffer(h, fh, buf); err != nil {
			f.mu.Lock()
			f.failed = true
			f.mu.Unlock()
			l.sendFileErr(f.entry.ID, 10, "hash read: "+err.Error())
			s.fail(err)
			return
		}
		f.mu.Lock()
		want := f.hashVal
		f.mu.Unlock()
		if h.Sum64() != want {
			f.mu.Lock()
			f.failed = true
			f.mu.Unlock()
			l.sendFileErr(f.entry.ID, 11, "xxhash mismatch")
			s.fail(fmt.Errorf("xxhash mismatch file %d", f.entry.ID))
			return
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finalized || f.failed {
		return
	}
	if f.f == nil {
		// handle may have been closed after a lane drop; reopen to verify/rename
		if fh, err := os.Open(f.partPath); err == nil {
			f.f = fh
		}
	}
	if f.f != nil {
		f.f.Close()
		f.f = nil
	}
	if err := os.Rename(f.partPath, f.finalPath); err != nil {
		f.failed = true
		l.sendFileErr(f.entry.ID, 12, "rename: "+err.Error())
		s.fail(err)
		return
	}
	os.Remove(f.metaPath)
	// 大文件只在收完时改一次时间，路径不热，用普通 os.Chtimes 即可。
	// 极速模式也写（每大文件一次 syscall 可忽略），保证重发时能靠 size+mtime 精确判重，
	// 不会把同大小的新 APK 误当旧文件跳过。
	os.Chtimes(f.finalPath, time.Unix(f.entry.MTime, 0), time.Unix(f.entry.MTime, 0))
	f.finalized = true
	s.doneFiles.Add(1)
	s.checkComplete()
}

// onCancel 处理发送端主动取消：立刻落盘续传位图、关掉文件句柄、
// 把会话从表里摘掉（下次重发不会被挡成 busy），并把 canceled 进度推给 UI。
// 不这么做的话接收端要干等 laneIdleTimeout(20s) 读超时才能反应过来。
func (r *Receiver) onCancel(l *recvLane) {
	s := l.sess
	if !s.canceled.Swap(true) {
		s.persistAll()
		s.closeFiles()
		s.stopOnce.Do(func() { close(s.stopCh) })
		r.mu.Lock()
		// 只删还是这个会话的条目，防止误删同 ID 的新会话
		if cur, ok := r.sessions[s.id]; ok && cur == s {
			delete(r.sessions, s.id)
		}
		r.mu.Unlock()
		s.laneMu.Lock()
		var man proto.Manifest
		if s.man != nil {
			man = *s.man
		}
		s.laneMu.Unlock()
		if r.opts.Progress != nil {
			r.opts.Progress(Stats{Phase: "canceled", TotalBytes: man.TotalSize, SentBytes: s.recvBytes.Load(), TotalFiles: man.FileCount, DoneFiles: int(s.doneFiles.Load()), ElapsedMs: time.Since(s.start).Milliseconds(), Peer: s.peerName})
		}
	}
	// 本 lane 回个 ack 再退出；其余 lane 由对端关连接自然收尾。
	ack := proto.SessionAck{OK: false, Reason: "canceled by sender", Files: int(s.doneFiles.Load()), Bytes: s.recvBytes.Load()}
	p, _ := json.Marshal(ack)
	l.write(proto.AppendFrame(nil, proto.TSessionAck, 0, p))
}

func (r *Receiver) onSessionDone(l *recvLane) {
	s := l.sess
	s.doneOnce.Do(func() { close(s.doneCh) })
	select {
	case <-s.completeCh:
	case <-time.After(300 * time.Second):
	}
	ok := s.errCount.Load() == 0 && int(s.doneFiles.Load()) >= s.expected
	elapsed := time.Since(s.start)
	s.laneMu.Lock()
	var man proto.Manifest
	if s.man != nil {
		man = *s.man
	}
	// MANIFEST 只走 lane0；如果 SESSION_DONE 先到别的 lane，s.man 可能还是空的。
	// 另外只发单个文件时发送端给不出 rootName，也要在这里补一个名字，
	// 否则对端历史记录里只有设备名，看不出到底传了什么。
	if man.RootName == "" {
		for i := range man.Files {
			if !man.Files[i].Dir && man.Files[i].Path != "" {
				man.RootName = filepath.Base(man.Files[i].Path)
				break
			}
		}
	}
	if man.RootName == "" && s.dir != "" {
		man.RootName = filepath.Base(s.dir)
	}
	s.laneMu.Unlock()
	ack := proto.SessionAck{OK: ok, Files: int(s.doneFiles.Load()), Bytes: s.recvBytes.Load(), Errors: int(s.errCount.Load()), ElapsedMs: elapsed.Milliseconds()}
	if !ok {
		if e := s.firstErr.Load(); e != nil {
			ack.Reason = e.(error).Error()
		} else {
			ack.Reason = "incomplete"
		}
	}
	p, _ := json.Marshal(ack)
	l.write(proto.AppendFrame(nil, proto.TSessionAck, 0, p))
	if r.opts.OnSessionDone != nil {
		r.opts.OnSessionDone(&man, ok, ack.Files, ack.Bytes, elapsed)
	}
	if r.opts.Progress != nil {
		r.opts.Progress(Stats{Phase: "done", TotalBytes: man.TotalSize, SentBytes: s.recvBytes.Load(), TotalFiles: man.FileCount, DoneFiles: int(s.doneFiles.Load()), ElapsedMs: elapsed.Milliseconds(), Peer: s.peerName})
	}
	s.stopOnce.Do(func() { close(s.stopCh) })
}

func (r *Receiver) progressLoop(s *recvSession) {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	var lastBytes, lastUSB, lastWiFi, last24, last5 int64
	lastT := s.start
	for {
		select {
		case <-s.stopCh:
			return
		case now := <-t.C:
			// 取消/完成可能刚好在 tick 之前发生：这条 receiving 会晚于
			// canceled/done 推给 UI，把状态又打回「接收中」。
			select {
			case <-s.stopCh:
				return
			default:
			}
			rb := s.recvBytes.Load()
			ub := s.usbBytes.Load()
			wb := s.wifiBytes.Load()
			b24 := s.wifi24Bytes.Load()
			b5 := s.wifi5Bytes.Load()
			dt := now.Sub(lastT).Seconds()
			speed := float64(rb-lastBytes) / dt
			usbSpeed := float64(ub-lastUSB) / dt
			wifiSpeed := float64(wb-lastWiFi) / dt
			speed24 := float64(b24-last24) / dt
			speed5 := float64(b5-last5) / dt
			lastBytes, lastUSB, lastWiFi, last24, last5, lastT = rb, ub, wb, b24, b5, now
			s.laneMu.Lock()
			man := s.man
			s.laneMu.Unlock()
			total := int64(0)
			nfiles := 0
			if man != nil {
				total = man.TotalSize
				nfiles = man.FileCount
			}
			r.opts.Progress(Stats{Phase: "receiving", TotalBytes: total, SentBytes: rb, TotalFiles: nfiles, DoneFiles: int(s.doneFiles.Load()), SpeedBps: speed, USBSpeedBps: usbSpeed, WiFiSpeedBps: wifiSpeed, WiFi24SpeedBps: speed24, WiFi5SpeedBps: speed5, ElapsedMs: now.Sub(s.start).Milliseconds(), Peer: s.peerName})
		}
	}
}

func countBits(b []byte) int {
	n := 0
	for _, x := range b {
		for x != 0 {
			x &= x - 1
			n++
		}
	}
	return n
}
