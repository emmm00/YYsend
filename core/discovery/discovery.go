// Package discovery implements FishSend LAN peer discovery.
//
// Three transports are used together because no single one works everywhere:
//   - UDP multicast to 239.255.42.99:42991, joined and sent on every interface
//   - directed broadcast (e.g. 192.168.43.255) on every interface, which phone
//     hotspots usually forward when they drop multicast
//   - unicast probes to already-known peers, to keep TTLs alive
//
// Refresh() forces an immediate round of all three (used by the UI button).
package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"fishsend/core/proto"

	"golang.org/x/net/ipv4"
)

const (
	announceInterval = 2 * time.Second
	peerTTL          = 7 * time.Second
)

type Announce struct {
	Name string `json:"name"`
	Type string `json:"type"` // "win" | "android"
	Port int    `json:"port"`
	ID   string `json:"id"`
	Ver  int    `json:"ver"`
	Busy bool   `json:"busy"`
}

type Peer struct {
	Announce
	Addr     string    `json:"addr"` // ip:port of TCP service (primary)
	IP       string    `json:"ip"`   // source IP of announcement (primary)
	LastSeen time.Time `json:"lastSeen"`

	// IPs 是这台设备**全部**网卡的源 IP（不含端口），按发现的先后顺序去重累积。
	//
	// 为什么需要：手机开双 WLAN 时 2.4G 与 5G 各有一个 IP，而 announceRound()
	// 是逐网卡各发一次的（Discovery.kt），所以 PC 会收到同一个 ID 的多个源 IP。
	// 旧代码直接用 map[ID] = Peer{...} 覆盖，后到的把先到的顶掉 —— 结果 PC 只
	// 看得见一个 IP，多轨无从连起。多轨发送要的就是这份完整名单。
	IPs []string `json:"ips,omitempty"`
}

// Addrs 返回这台设备所有可用于建连的 ip:port（多轨发送直接喂给 SendMulti）。
// 第一条永远是主地址，保证单通道调用方拿到的和以前一致。
func (p Peer) Addrs() []string {
	out := make([]string, 0, len(p.IPs)+1)
	seen := map[string]bool{}
	if p.Addr != "" {
		out = append(out, p.Addr)
		seen[p.Addr] = true
	}
	_, port, err := net.SplitHostPort(p.Addr)
	if err != nil || port == "" {
		port = fmt.Sprint(p.Port)
	}
	for _, ip := range p.IPs {
		a := net.JoinHostPort(ip, port)
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out
}

type Service struct {
	Self Announce

	mu     sync.Mutex
	peers  map[string]*Peer // key = ID
	stop   chan struct{}
	done   chan struct{}
	kick   chan struct{} // buffered(1): request an immediate announce round
	scount int           // number of announce rounds sent (for /api/state)

	discPort int // UDP port we discover on (multicast group port)
}

func New(self Announce) *Service {
	if self.Ver == 0 {
		self.Ver = proto.Version
	}
	return &Service{
		Self:  self,
		peers: map[string]*Peer{},
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
		kick:  make(chan struct{}, 1),
	}
}

func (s *Service) Peers() []Peer {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	out := make([]Peer, 0, len(s.peers))
	for id, p := range s.peers {
		if now.Sub(p.LastSeen) > peerTTL {
			delete(s.peers, id)
			continue
		}
		out = append(out, *p)
	}
	return out
}

// Refresh asks the send loop to announce + probe right now instead of waiting
// for the next tick. Non-blocking; safe to call from any goroutine.
func (s *Service) Refresh() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Rounds returns how many announce rounds have been sent (diagnostics).
func (s *Service) Rounds() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scount
}

func (s *Service) Stop() {
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	<-s.done
}

// Start begins announcing + listening. Returns after sockets are bound.
func (s *Service) Start() error {
	gaddr, err := net.ResolveUDPAddr("udp4", proto.McastAddr)
	if err != nil {
		return err
	}
	s.discPort = gaddr.Port
	// listen socket: multicast group joined on all suitable interfaces, and it
	// also receives broadcasts (bound to the wildcard on the group port).
	lc := net.ListenConfig{Control: reuseControl}
	lconn, err := lc.ListenPacket(context.Background(), "udp4", fmt.Sprintf(":%d", gaddr.Port))
	if err != nil {
		return err
	}
	// send socket: broadcast enabled, multicast egress chosen per interface.
	sc := net.ListenConfig{Control: broadcastControl}
	sconn, err := sc.ListenPacket(context.Background(), "udp4", ":0")
	if err != nil {
		lconn.Close()
		return err
	}
	joinAll(lconn)

	go s.recvLoop(lconn)
	go s.sendLoop(sconn, gaddr)
	go func() {
		<-s.stop
		lconn.Close()
		sconn.Close()
		close(s.done)
	}()
	return nil
}

func (s *Service) sendLoop(conn net.PacketConn, gaddr *net.UDPAddr) {
	t := time.NewTicker(announceInterval)
	defer t.Stop()
	pc := ipv4.NewPacketConn(conn)
	s.announceRound(conn, pc, gaddr)
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.announceRound(conn, pc, gaddr)
		case <-s.kick:
			s.announceRound(conn, pc, gaddr)
		}
	}
}

// announceRound sends our announcement over multicast on every interface, then
// over each interface's directed broadcast address, then unicast-probes every
// peer we already know. Any one of these getting through is enough to be seen.
func (s *Service) announceRound(conn net.PacketConn, pc *ipv4.PacketConn, gaddr *net.UDPAddr) {
	s.mu.Lock()
	self := s.Self
	s.scount++
	s.mu.Unlock()

	b, err := json.Marshal(self)
	if err != nil {
		return
	}

	var ifaces []net.Interface
	if all, err := net.Interfaces(); err == nil {
		for _, ifc := range all {
			if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
				continue
			}
			ifaces = append(ifaces, ifc)
		}
	}

	// 1) multicast, once per interface so the egress never falls back to a
	//    default route on a different (e.g. cellular) interface.
	for i := range ifaces {
		ifc := ifaces[i]
		if ifc.Flags&net.FlagMulticast == 0 {
			continue
		}
		if pc != nil {
			_ = pc.SetMulticastInterface(&ifc)
			_ = pc.SetMulticastTTL(4)
			_ = pc.SetMulticastLoopback(false)
		}
		_, _ = conn.WriteTo(b, gaddr)
	}
	if len(ifaces) == 0 {
		_, _ = conn.WriteTo(b, gaddr)
	}

	// 2) directed broadcast per interface + the limited broadcast address.
	for _, ba := range ifaceBroadcastAddrs() {
		if a, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(ba, fmt.Sprint(gaddr.Port))); err == nil {
			_, _ = conn.WriteTo(b, a)
		}
	}
	if a, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("255.255.255.255:%d", gaddr.Port)); err == nil {
		_, _ = conn.WriteTo(b, a)
	}

	// 3) unicast probes keep known peers from ageing out on multicast-hostile APs.
	probe := []byte(`{"probe":true}`)
	port := s.discPort
	for _, p := range s.Peers() {
		if p.IP == "" {
			continue
		}
		if pa, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(p.IP, fmt.Sprint(port))); err == nil {
			_, _ = conn.WriteTo(probe, pa)
		}
	}
}

func (s *Service) recvLoop(conn net.PacketConn) {
	buf := make([]byte, 4096)
	// 反向单播兜底：收到未知设备的 announce 就回一条单播给自己。
	// 手机开热点时，热点方（AP）的组播常常发不出去（默认路由在蜂窝上），
	// 但客户端→AP 这个方向是通的。只要 AP 沿原路回一条，客户端立刻就能
	// 发现它 —— 单向不通的链路就这样被补成双向。
	// 限流：每个 peer 1 秒最多回一次，避免广播风暴。
	replied := map[string]time.Time{}
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			select {
			case <-s.stop:
				return
			default:
			}
			if ne, ok := err.(net.Error); ok && ne.Temporary() {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			return
		}
		var a Announce
		if json.Unmarshal(buf[:n], &a) != nil || a.ID == "" || a.Port == 0 {
			// probe? reply with our announcement (unicast)
			if strings.Contains(string(buf[:n]), `"probe"`) {
				s.mu.Lock()
				self := s.Self
				s.mu.Unlock()
				b, _ := json.Marshal(self)
				// 必须回给对方的发现端口（42991），不能回源端口 ——
				// 对方是用临时端口的 send socket 发的，那个端口上没人读。
				if ua, ok := from.(*net.UDPAddr); ok {
					if pa, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(ua.IP.String(), fmt.Sprint(s.discPort))); err == nil {
						_, _ = conn.WriteTo(b, pa)
					}
				}
			}
			continue
		}
		if a.ID == s.Self.ID {
			continue
		}
		ip := ""
		if ua, ok := from.(*net.UDPAddr); ok {
			ip = ua.IP.String()
		}
		s.mu.Lock()
		_, known := s.peers[a.ID]
		s.mu.Unlock()

		// 未知设备（或首次见到它）就沿原路单播回一条，把单向链路补成双向。
		if !known && ip != "" {
			if last, ok := replied[ip]; !ok || time.Since(last) > time.Second {
				replied[ip] = time.Now()
				s.mu.Lock()
				self := s.Self
				s.mu.Unlock()
				if b, err := json.Marshal(self); err == nil {
					if pa, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(ip, fmt.Sprint(s.discPort))); err == nil {
						_, _ = conn.WriteTo(b, pa)
					}
				}
			}
		}
		if len(replied) > 256 {
			now := time.Now()
			for k, v := range replied {
				if now.Sub(v) > time.Minute {
					delete(replied, k)
				}
			}
		}

		s.mu.Lock()
		// 同一个 ID 从不同网卡 announce 时不能覆盖，要把 IP 累积起来 —— 双 WLAN
		// 的手机就是靠这一条让 PC 拿到两份地址，多轨才有第二条路可走。
		if prev, ok := s.peers[a.ID]; ok && prev != nil {
			prev.Announce = a
			prev.LastSeen = time.Now()
			if prev.Addr == "" {
				prev.Addr = net.JoinHostPort(ip, fmt.Sprint(a.Port))
				prev.IP = ip
			}
			dup := false
			for _, x := range prev.IPs {
				if x == ip {
					dup = true
					break
				}
			}
			if !dup {
				prev.IPs = append(prev.IPs, ip)
			}
		} else {
			s.peers[a.ID] = &Peer{Announce: a, Addr: net.JoinHostPort(ip, fmt.Sprint(a.Port)), IP: ip, IPs: []string{ip}, LastSeen: time.Now()}
		}
		s.mu.Unlock()
	}
}

func (s *Service) SetBusy(busy bool) {
	s.mu.Lock()
	s.Self.Busy = busy
	s.mu.Unlock()
}

// localIPv4s returns non-loopback IPv4 addresses of this host.
func LocalIPv4s() []string {
	var out []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 != nil && !ip4.IsLoopback() {
				out = append(out, ip4.String())
			}
		}
	}
	return out
}
