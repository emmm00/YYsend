// Package backuphub 在 YYsend 电脑端内置一个带 Basic 认证的 WebDAV 仓库服务。
//
// 平板上的 DataBackup（魔改版由电脑端驱动，或官方版手工配置云端 WebDAV）把 restic/rustic
// 仓库直接读写到电脑硬盘上：备份 = 直写电脑，恢复 = 直读电脑，不再落地平板再倒传。
package backuphub

import (
	"crypto/subtle"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/webdav"
)

// Config 是备份仓库的持久化配置（fishsend.json -> backupRepo）。
type Config struct {
	Enabled  bool   `json:"enabled"`
	Dir      string `json:"dir"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// RecentDir 是仓库目录下的一级子目录（通常一个设备/仓库一个），用于界面展示最近活动。
type RecentDir struct {
	Name    string `json:"name"`
	ModTime int64  `json:"modTime"`
	Dirs    int    `json:"dirs"`
	Files   int    `json:"files"`
}

// Status 是给界面/接口看的运行状态。
type Status struct {
	Enabled      bool        `json:"enabled"`
	Running      bool        `json:"running"`
	Error        string      `json:"error,omitempty"`
	Dir          string      `json:"dir"`
	Port         int         `json:"port"`
	User         string      `json:"user"`
	URLs         []string    `json:"urls"`
	Requests     int64       `json:"requests"`
	BytesIn      int64       `json:"bytesIn"`
	BytesOut     int64       `json:"bytesOut"`
	LastAt       int64       `json:"lastAt"`
	LastMethod   string      `json:"lastMethod"`
	LastPath     string      `json:"lastPath"`
	LastStatus   int         `json:"lastStatus"`
	LastDuration int64       `json:"lastDurationMs"`
	Recent       []RecentDir `json:"recent"`
}

type lastInfo struct {
	mu     sync.Mutex
	method string
	path   string
	code   int
	durMs  int64
}

// Hub 管理 WebDAV 服务的启动、停止与活动统计。
type Hub struct {
	mu       sync.Mutex
	cfg      Config
	srv      *http.Server
	ln       net.Listener
	running  bool
	startErr error

	requests atomic.Int64
	bytesIn  atomic.Int64
	bytesOut atomic.Int64
	lastAt   atomic.Int64
	last     lastInfo
}

func New() *Hub { return &Hub{} }

func (h *Hub) Config() Config {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg
}

// Apply 应用新配置：先停旧实例，再在启用时重新监听。
// 返回 nil 表示服务已按配置运行（或按配置关闭）。
func (h *Hub) Apply(cfg Config) error {
	cfg.Dir = strings.TrimSpace(cfg.Dir)
	cfg.User = strings.TrimSpace(cfg.User)
	if cfg.Port <= 0 || cfg.Port > 65535 {
		cfg.Port = 42995
	}
	if cfg.User == "" {
		cfg.User = "yysend"
	}
	if cfg.Dir == "" {
		return fmt.Errorf("备份仓库目录不能为空")
	}
	abs, err := filepath.Abs(cfg.Dir)
	if err != nil {
		return fmt.Errorf("备份仓库目录无效：%w", err)
	}
	cfg.Dir = abs

	if cfg.Enabled {
		if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
			return fmt.Errorf("创建备份仓库目录失败：%w", err)
		}
		// 探一次可写，避免界面显示运行中、实际上传全部 500。
		probe := filepath.Join(cfg.Dir, ".yy-write-probe")
		if f, err := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY, 0o644); err != nil {
			return fmt.Errorf("备份仓库目录不可写：%w", err)
		} else {
			f.Close()
			os.Remove(probe)
		}
	}

	h.mu.Lock()
	h.stopLocked()
	h.cfg = cfg
	if !cfg.Enabled {
		h.startErr = nil
		h.mu.Unlock()
		return nil
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", cfg.Port))
	if err != nil {
		h.startErr = fmt.Errorf("监听端口 %d 失败（可能被其它程序占用）：%w", cfg.Port, err)
		err = h.startErr
		h.mu.Unlock()
		return err
	}
	srv := &http.Server{
		Handler:           h.handler(cfg),
		ReadHeaderTimeout: 30 * time.Second,
		// 不设 WriteTimeout/ReadTimeout：备份大仓库可能持续数小时。
	}
	h.srv = srv
	h.ln = ln
	h.running = true
	h.startErr = nil
	h.mu.Unlock()

	go func() {
		serveErr := srv.Serve(ln)
		h.mu.Lock()
		if h.srv == srv {
			h.running = false
			if serveErr != nil && serveErr != http.ErrServerClosed {
				h.startErr = serveErr
			}
		}
		h.mu.Unlock()
	}()
	return nil
}

func (h *Hub) stopLocked() {
	if h.srv != nil {
		_ = h.srv.Close()
		h.srv = nil
	}
	h.ln = nil
	h.running = false
}

// Stop 停止服务。
func (h *Hub) Stop() {
	h.mu.Lock()
	h.stopLocked()
	h.mu.Unlock()
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	n      int64
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.n += int64(n)
	return n, err
}

func (h *Hub) handler(cfg Config) http.Handler {
	dav := &webdav.Handler{
		Prefix:     "/",
		FileSystem: webdav.Dir(cfg.Dir),
		LockSystem: webdav.NewMemLS(),
	}
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		// 按实际收到的请求体字节计数（分片上传走 chunked，Content-Length 为 -1）。
		if (r.Method == http.MethodPut || r.Method == http.MethodPost) && r.Body != nil {
			r.Body = &countReadCloser{r: r.Body, n: &h.bytesIn}
		}
		dav.ServeHTTP(rec, r)
		code := rec.status
		if code == 0 {
			code = http.StatusOK
		}
		h.requests.Add(1)
		h.bytesOut.Add(rec.n)
		h.lastAt.Store(time.Now().UnixMilli())
		h.last.mu.Lock()
		h.last.method = r.Method
		h.last.path = r.URL.Path
		h.last.code = code
		h.last.durMs = time.Since(start).Milliseconds()
		h.last.mu.Unlock()
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		userOK := subtle.ConstantTimeCompare([]byte(u), []byte(cfg.User)) == 1
		passOK := subtle.ConstantTimeCompare([]byte(p), []byte(cfg.Password)) == 1
		if !ok || !userOK || !passOK {
			w.Header().Set("WWW-Authenticate", `Basic realm="YYsend Backup", charset="UTF-8"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r)
	})
}

type countReadCloser struct {
	r io.ReadCloser
	n *atomic.Int64
}

func (c *countReadCloser) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.n.Add(int64(n))
	}
	return n, err
}

func (c *countReadCloser) Close() error { return c.r.Close() }

// LocalIPv4s 返回本机非回环 IPv4（私有网段优先），与发现服务用的网卡集合一致。
func LocalIPv4s() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	type item struct {
		ip    string
		score int
	}
	var items []item
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			s := ip.String()
			score := 1
			if ip.IsPrivate() {
				score = 3
			}
			if strings.HasPrefix(s, "169.254.") {
				continue
			}
			items = append(items, item{ip: s, score: score})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		return items[i].ip < items[j].ip
	})
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, it := range items {
		if seen[it.ip] {
			continue
		}
		seen[it.ip] = true
		out = append(out, it.ip)
	}
	return out
}

// Status 汇总当前状态、最近一次 WebDAV 请求与仓库目录概况。
func (h *Hub) Status() Status {
	h.mu.Lock()
	cfg := h.cfg
	running := h.running
	errStr := ""
	if h.startErr != nil {
		errStr = h.startErr.Error()
	}
	h.mu.Unlock()

	st := Status{
		Enabled:  cfg.Enabled,
		Running:  running,
		Error:    errStr,
		Dir:      cfg.Dir,
		Port:     cfg.Port,
		User:     cfg.User,
		Requests: h.requests.Load(),
		BytesIn:  h.bytesIn.Load(),
		BytesOut: h.bytesOut.Load(),
		LastAt:   h.lastAt.Load(),
	}
	for _, ip := range LocalIPv4s() {
		st.URLs = append(st.URLs, fmt.Sprintf("http://%s:%d", ip, cfg.Port))
	}
	if len(st.URLs) == 0 {
		st.URLs = append(st.URLs, fmt.Sprintf("http://127.0.0.1:%d", cfg.Port))
	}
	h.last.mu.Lock()
	st.LastMethod = h.last.method
	st.LastPath = h.last.path
	st.LastStatus = h.last.code
	st.LastDuration = h.last.durMs
	h.last.mu.Unlock()

	if cfg.Dir != "" {
		if entries, err := os.ReadDir(cfg.Dir); err == nil {
			for _, e := range entries {
				if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
					continue
				}
				info, err := e.Info()
				if err != nil {
					continue
				}
				rd := RecentDir{Name: e.Name(), ModTime: info.ModTime().UnixMilli()}
				walkDirCounts(filepath.Join(cfg.Dir, e.Name()), 0, &rd)
				st.Recent = append(st.Recent, rd)
			}
		}
		sort.Slice(st.Recent, func(i, j int) bool { return st.Recent[i].ModTime > st.Recent[j].ModTime })
		if len(st.Recent) > 8 {
			st.Recent = st.Recent[:8]
		}
	}
	if st.Recent == nil {
		st.Recent = []RecentDir{}
	}
	return st
}

func walkDirCounts(dir string, depth int, rd *RecentDir) {
	if depth > 4 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			rd.Dirs++
			walkDirCounts(filepath.Join(dir, e.Name()), depth+1, rd)
		} else {
			rd.Files++
		}
	}
}
