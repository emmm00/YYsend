package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// HistKind 区分发送和接收记录。
type HistKind string

const (
	HistSend HistKind = "send"
	HistRecv HistKind = "recv"
)

// HistEntry 是一条传输历史。
type HistEntry struct {
	ID       int64    `json:"id"`
	Kind     HistKind `json:"kind"`     // send / recv
	Peer     string   `json:"peer"`     // 对方名字或地址
	Addr     string   `json:"addr"`     // 对方地址（发送）
	RootName string   `json:"rootName"` // 文件夹名
	Files    int      `json:"files"`    // 文件个数
	Bytes    int64    `json:"bytes"`    // 总字节
	Elapsed  int64    `json:"elapsed"`  // 毫秒
	AvgMBps  float64  `json:"avgMBps"`  // 平均速度
	OK       bool     `json:"ok"`
	Dir      string   `json:"dir"` // 落盘目录
	// Paths 是发送记录的本地源路径（目录或文件），给历史里的「打开文件所在位置」用。
	Paths []string `json:"paths,omitempty"`
	At    int64    `json:"at"` // Unix 毫秒
}

// History 是带持久化的历史记录表，上限 200 条（按时间倒序）。
type History struct {
	mu      sync.Mutex
	entries []HistEntry
	path    string
	seq     int64
}

const historyMax = 200

// loadHistory 从 path 读历史；文件不存在或损坏时返回空表。
func loadHistory(path string) *History {
	h := &History{path: path}
	if b, err := os.ReadFile(path); err == nil {
		var wrap struct {
			Seq     int64       `json:"seq"`
			Entries []HistEntry `json:"entries"`
		}
		if err := json.Unmarshal(b, &wrap); err == nil {
			h.entries = wrap.Entries
			h.seq = wrap.Seq
		}
	}
	if h.seq == 0 {
		for _, e := range h.entries {
			if e.ID > h.seq {
				h.seq = e.ID
			}
		}
	}
	return h
}

// Add 追加一条记录并落盘，返回带 ID 的条目。
func (h *History) Add(e HistEntry) HistEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	e.ID = h.seq
	if e.At == 0 {
		e.At = time.Now().UnixMilli()
	}
	// 头插，保持最新在前
	h.entries = append(h.entries, HistEntry{})
	copy(h.entries[1:], h.entries)
	h.entries[0] = e
	if len(h.entries) > historyMax {
		h.entries = h.entries[:historyMax]
	}
	h.saveLocked()
	return e
}

// List 返回快照（最新在前）。
func (h *History) List() []HistEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]HistEntry, len(h.entries))
	copy(out, h.entries)
	return out
}

// Clear 清空历史。
func (h *History) Clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = nil
	h.saveLocked()
}

func (h *History) saveLocked() {
	if h.path == "" {
		return
	}
	wrap := struct {
		Seq     int64       `json:"seq"`
		Entries []HistEntry `json:"entries"`
	}{h.seq, h.entries}
	b, err := json.MarshalIndent(wrap, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(h.path), 0o755)
	// 先写临时文件再改名，避免写一半断电留下坏文件
	tmp := h.path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, h.path)
	}
}
