// Package proto implements the FishSend FS1 wire protocol (see PROTOCOL.md).
package proto

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
)

const (
	Version       = 1
	DefaultPort   = 42990
	McastAddr     = "239.255.42.99:42991"
	DefaultChunk  = 2 << 20 // 2MB large-file chunk
	DefaultInline = 1 << 20 // 1MB small-file inline threshold
	MaxFrame      = 64 << 20
	SockBuf       = 4 << 20

	HandshakeSize = 32 // magic4+ver2+laneIdx2+laneCount2+flags4+session16+nameLen2
	AckSize       = 24
	FileDataHdr   = 28
	FrameHdr      = 8 // type1+flags1+rsv2+len4
)

// Session flags (bitmask).
const (
	FlagCRC    uint32 = 1 << 0 // per-chunk CRC32C
	FlagXXHash uint32 = 1 << 1 // whole-file xxhash64 (extra disk read)
	FlagResume uint32 = 1 << 2 // resume support
	// FlagKeepMTime 让接收端在落盘时保留源文件的修改时间。
	// 代价实测约 75µs/文件（Windows 上要额外一次 FileTime 系统调用），
	// 在 2 万小文件的场景下等于 0.7~1.6 秒的纯开销。
	// 追求极限速度时可以关掉：关掉后接收端一个 stat/utimes 都不做。
	FlagKeepMTime uint32 = 1 << 3
)

// Lane ack status.
const (
	AckOK     uint16 = 0
	AckBusy   uint16 = 1
	AckDenied uint16 = 2
)

// Frame types.
const (
	TManifest    uint8 = 1
	TManifestAck uint8 = 2
	TFileData    uint8 = 3
	TFileHash    uint8 = 4
	TFileErr     uint8 = 5
	TSessionDone uint8 = 6
	TSessionAck  uint8 = 7
	TError       uint8 = 8
	TPing        uint8 = 9
	TPong        uint8 = 10
	// TCancel 由发送端在用户主动取消/出错退出时广播到所有 lane：
	// 接收端收到后立刻落盘续传位图并释放会话，不用等 20 秒读超时。
	TCancel uint8 = 11
)

// FILE_DATA dflags.
const DLast uint32 = 1 << 0

var crcTable = crc32.MakeTable(crc32.Castagnoli)

func CRC(b []byte) uint32 { return crc32.Checksum(b, crcTable) }

var (
	ErrBadMagic   = errors.New("proto: bad magic")
	ErrVersion    = errors.New("proto: version mismatch")
	ErrFrameLarge = errors.New("proto: frame too large")
)

type Handshake struct {
	LaneIdx   uint16
	LaneCount uint16
	Flags     uint32
	SessionID [16]byte
	Name      string
}

func (h *Handshake) Marshal(dst []byte) []byte {
	dst = append(dst, 'F', 'S', 'H', '1')
	dst = binary.LittleEndian.AppendUint16(dst, Version)
	dst = binary.LittleEndian.AppendUint16(dst, h.LaneIdx)
	dst = binary.LittleEndian.AppendUint16(dst, h.LaneCount)
	dst = binary.LittleEndian.AppendUint32(dst, h.Flags)
	dst = append(dst, h.SessionID[:]...)
	dst = binary.LittleEndian.AppendUint16(dst, uint16(len(h.Name)))
	dst = append(dst, h.Name...)
	return dst
}

func ParseHandshake(b []byte) (*Handshake, error) {
	if len(b) < HandshakeSize || string(b[:4]) != "FSH1" {
		return nil, ErrBadMagic
	}
	if binary.LittleEndian.Uint16(b[4:6]) != Version {
		return nil, ErrVersion
	}
	h := &Handshake{
		LaneIdx:   binary.LittleEndian.Uint16(b[6:8]),
		LaneCount: binary.LittleEndian.Uint16(b[8:10]),
		Flags:     binary.LittleEndian.Uint32(b[10:14]),
		Name:      string(b[HandshakeSize:]),
	}
	copy(h.SessionID[:], b[14:30])
	if int(binary.LittleEndian.Uint16(b[30:32])) != len(b)-HandshakeSize {
		return nil, fmt.Errorf("proto: handshake name length mismatch")
	}
	return h, nil
}

type LaneAck struct {
	Status    uint16
	Flags     uint32
	ChunkSize uint32
	MaxInline uint32
	RecvLanes uint32
}

func (a *LaneAck) Marshal(dst []byte) []byte {
	dst = append(dst, 'F', 'S', 'A', '1')
	dst = binary.LittleEndian.AppendUint16(dst, Version)
	dst = binary.LittleEndian.AppendUint16(dst, a.Status)
	dst = binary.LittleEndian.AppendUint32(dst, a.Flags)
	dst = binary.LittleEndian.AppendUint32(dst, a.ChunkSize)
	dst = binary.LittleEndian.AppendUint32(dst, a.MaxInline)
	dst = binary.LittleEndian.AppendUint32(dst, a.RecvLanes)
	return dst
}

func ParseLaneAck(b []byte) (*LaneAck, error) {
	if len(b) < AckSize || string(b[:4]) != "FSA1" {
		return nil, ErrBadMagic
	}
	if binary.LittleEndian.Uint16(b[4:6]) != Version {
		return nil, ErrVersion
	}
	return &LaneAck{
		Status:    binary.LittleEndian.Uint16(b[6:8]),
		Flags:     binary.LittleEndian.Uint32(b[8:12]),
		ChunkSize: binary.LittleEndian.Uint32(b[12:16]),
		MaxInline: binary.LittleEndian.Uint32(b[16:20]),
		RecvLanes: binary.LittleEndian.Uint32(b[20:24]),
	}, nil
}

// ---- frames ----

func AppendFrame(dst []byte, typ uint8, flags uint8, payload []byte) []byte {
	dst = append(dst, typ, flags, 0, 0)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(payload)))
	dst = append(dst, payload...)
	return dst
}

func AppendFileDataHdr(dst []byte, fileID, offset uint64, dataLen, crc, dflags uint32) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, fileID)
	dst = binary.LittleEndian.AppendUint64(dst, offset)
	dst = binary.LittleEndian.AppendUint32(dst, dataLen)
	dst = binary.LittleEndian.AppendUint32(dst, crc)
	dst = binary.LittleEndian.AppendUint32(dst, dflags)
	return dst
}

// AppendFileDataHdrInto writes a 28-byte FILE_DATA header in place at buf[at:at+28].
// The caller must have already sized buf to at least at+FileDataHdr.
func AppendFileDataHdrInto(buf []byte, at int, fileID, offset uint64, dataLen, crc, dflags uint32) {
	binary.LittleEndian.PutUint64(buf[at:at+8], fileID)
	binary.LittleEndian.PutUint64(buf[at+8:at+16], offset)
	binary.LittleEndian.PutUint32(buf[at+16:at+20], dataLen)
	binary.LittleEndian.PutUint32(buf[at+20:at+24], crc)
	binary.LittleEndian.PutUint32(buf[at+24:at+28], dflags)
}

type FileDataInfo struct {
	FileID  uint64
	Offset  uint64
	DataLen uint32
	CRC     uint32
	DFlags  uint32
}

func ParseFileDataHdr(b []byte) FileDataInfo {
	return FileDataInfo{
		FileID:  binary.LittleEndian.Uint64(b[0:8]),
		Offset:  binary.LittleEndian.Uint64(b[8:16]),
		DataLen: binary.LittleEndian.Uint32(b[16:20]),
		CRC:     binary.LittleEndian.Uint32(b[20:24]),
		DFlags:  binary.LittleEndian.Uint32(b[24:28]),
	}
}

// ReadFrame reads one frame. If buf is large enough it is reused (zero alloc
// steady state); otherwise a new buffer is allocated.
func ReadFrame(r io.Reader, buf []byte) (typ uint8, flags uint8, payload []byte, err error) {
	var hdr [FrameHdr]byte
	if _, err = io.ReadFull(r, hdr[:]); err != nil {
		return
	}
	typ, flags = hdr[0], hdr[1]
	n := binary.LittleEndian.Uint32(hdr[4:8])
	if n > MaxFrame {
		err = ErrFrameLarge
		return
	}
	if uint32(cap(buf)) < n {
		buf = make([]byte, n)
	} else {
		buf = buf[:n]
	}
	if n > 0 {
		if _, err = io.ReadFull(r, buf); err != nil {
			return
		}
	}
	payload = buf
	return
}

// ---- JSON payloads ----

type FileEntry struct {
	ID    uint64 `json:"id"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	Dir   bool   `json:"dir,omitempty"`
}

type Manifest struct {
	Session   string      `json:"session"`
	RootName  string      `json:"rootName"`
	Files     []FileEntry `json:"files"`
	TotalSize int64       `json:"totalSize"`
	FileCount int         `json:"fileCount"`
}

type PartialFile struct {
	ID     uint64 `json:"id"`
	Bitmap []byte `json:"bitmap"` // base64 via encoding/json, 1 bit per chunk, 1=present
}

type ManifestAck struct {
	Accept    bool          `json:"accept"`
	Reason    string        `json:"reason,omitempty"`
	ChunkSize uint32        `json:"chunkSize"`
	MaxInline uint32        `json:"maxInline"`
	Done      []uint64      `json:"done,omitempty"`
	Partial   []PartialFile `json:"partial,omitempty"`
}

type SessionAck struct {
	OK        bool   `json:"ok"`
	Files     int    `json:"files"`
	Bytes     int64  `json:"bytes"`
	Errors    int    `json:"errors"`
	ElapsedMs int64  `json:"elapsedMs"`
	Reason    string `json:"reason,omitempty"`
}

type ErrPayload struct {
	Code uint32 `json:"code"`
	Msg  string `json:"msg"`
}
