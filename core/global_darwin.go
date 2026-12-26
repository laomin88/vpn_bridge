//go:build darwin && !ios

package piranha

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"syscall"
)

func isMacAddress(addr string) bool {
	i := peerIndex(addr)
	return i >= 0 && i%peerCount == MacPeer
}

var errOtherTunnel = errors.New("已有 VPN 或 TUN 正在接管 IPv4 流量，请先断开它再启用系统 TUN。")
var errLAN = errors.New("无法直连服务端，请确认 Mac 和手机在同一个 Wi-Fi 或热点，且地址没有变化。")
var errRoute = errors.New("TUN 路由未生效或网络已切换，已停止全局连接。")

// Connect on UDP selects an outgoing route without transmitting a packet.
// These addresses sample the two halves of the IPv4 routing table.
func routeSource(ip string) string {
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP(ip), Port: 80})
	if err != nil {
		return ""
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}

var routeSamples = []string{"1.1.1.1", "208.67.222.222"}

func localPath(ep netip.Addr) (netip.Prefix, error) {
	nics, err := net.Interfaces()
	if err != nil {
		return netip.Prefix{}, errLAN
	}
	sources := map[string]bool{}
	for _, ip := range routeSamples {
		sources[routeSource(ip)] = true
	}
	local := routeSource(ep.String())
	var best netip.Prefix
	for _, nic := range nics {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := nic.Addrs()
		for _, a := range addrs {
			p, e := netip.ParsePrefix(a.String())
			if e != nil || !p.Addr().Is4() {
				continue
			}
			ip := p.Addr().String()
			if isMacAddress(ip) || ip == gateway || (sources[ip] && (nic.Flags&net.FlagPointToPoint != 0 || strings.HasPrefix(nic.Name, "utun"))) {
				return best, errOtherTunnel
			}
			if nic.Flags&net.FlagPointToPoint == 0 && local == ip && p.Addr() != ep && privateNetwork(p) && p.Contains(ep) {
				best = p
			}
		}
	}
	if !best.IsValid() || ep.String() == gateway || isMacAddress(ep.String()) {
		return best, errLAN
	}
	return best, nil
}

type GlobalState struct {
	Phase     string `json:"phase"`
	Interface string `json:"interface"`
	Problem   string `json:"problem"`
}
type Global struct {
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	link    *macLink
	session *Server
	address string
	mu      sync.RWMutex
	state   GlobalState
}

func (g *Global) State() GlobalState { g.mu.RLock(); defer g.mu.RUnlock(); return g.state }
func (g *Global) set(phase, name, problem string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state = GlobalState{phase, name, problem}
}
func (g *Global) Status() Stats {
	select {
	case <-g.done:
		return Stats{}
	default:
		return g.session.Status()
	}
}
func (g *Global) Close() { g.cancel(); <-g.done }

func newGlobal(p *ClientProfile, lan netip.Prefix) (*Global, error) {
	return globalWithPolicy(p, lan, nil, nil)
}

// Bind only DIRECT sockets to the pre-TUN outbound interface. An unbound
// retry would re-enter the TUN. Never change system routes for a rule.
func directOnInterface(source string) (dialFunc, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for _, nic := range interfaces {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&(net.FlagPointToPoint|net.FlagLoopback) != 0 {
			continue
		}
		addrs, _ := nic.Addrs()
		for _, addr := range addrs {
			prefix, err := netip.ParsePrefix(addr.String())
			if err != nil || prefix.Addr().String() != source {
				continue
			}
			d := &net.Dialer{Control: func(_, _ string, c syscall.RawConn) error {
				var bindErr error
				if err := c.Control(func(fd uintptr) { bindErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, nic.Index) }); err != nil {
					return err
				}
				return bindErr
			}}
			return d.DialContext, nil
		}
	}
	return nil, errors.New("无法确定直连网卡，请检查当前网络。")
}
func globalWithPolicy(p *ClientProfile, lan netip.Prefix, policy *Policy, bypass dialFunc) (*Global, error) {
	l := newMacLink()
	session, err := newPacketClient(l, &lanBind{prefix: lan}, p, policy, bypass)
	if err != nil {
		return nil, err
	}
	if session.Activate(p) != nil {
		session.Close()
		return nil, errors.New("无法建立 WireGuard 隧道。")
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Global{ctx: ctx, cancel: cancel, done: make(chan struct{}), link: l, session: session, address: p.Address, state: GlobalState{Phase: "handshake"}}, nil
}

func StartGlobal(p *ClientProfile) (*Global, error) {
	return StartGlobalWithPolicy(p, nil)
}
func StartGlobalWithPolicy(p *ClientProfile, policy *Policy) (*Global, error) {
	if !isMacAddress(p.Address) {
		return nil, errMac
	}
	ep := netip.MustParseAddrPort(p.Endpoint).Addr()
	lan, err := localPath(ep)
	if err != nil {
		return nil, err
	}
	var bypass dialFunc
	if policy != nil {
		bypass, err = directOnInterface(routeSource(routeSamples[0]))
		if err != nil {
			return nil, err
		}
	}
	g, err := globalWithPolicy(p, lan, policy, bypass)
	if err != nil {
		return nil, err
	}
	go func() {
		problem := g.run(ep, lan)
		if problem != nil && g.ctx.Err() == nil {
			g.set("failed", "", problem.Error())
		}
		g.cancel()
		g.session.Close()
		close(g.done)
	}()
	return g, nil
}

func (g *Global) waitForHandshake() error {
	timeout := time.NewTimer(20 * time.Second)
	defer timeout.Stop()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-g.ctx.Done():
			return g.ctx.Err()
		case <-timeout.C:
			return errors.New("手机未响应，请确认服务端已启动且配置有效。")
		case <-tick.C:
			if g.session.Status().Handshake[0] > 0 {
				return nil
			}
		}
	}
}

func (g *Global) run(ep netip.Addr, lan netip.Prefix) error {
	if err := g.waitForHandshake(); err != nil {
		return err
	}
	g.set("authorization", "", "")
	socket, err := authorizeTUN(g.ctx)
	if err != nil {
		return err
	}
	defer socket.Close()
	defer context.AfterFunc(g.ctx, func() { socket.Close() })()
	socket.SetDeadline(time.Now().Add(15 * time.Second))
	g.set("configuring", "", "")
	// Only pass the validated host byte, never a string, to the helper.
	selector := netip.MustParseAddr(g.address).As4()[3]
	if _, err = socket.Write([]byte{selector}); err != nil {
		return errHelper
	}
	file, name, err := receiveTUN(socket)
	if err != nil {
		return err
	}
	if err = g.link.attach(file); err != nil {
		return err
	}
	if routeSource(ep.String()) != lan.Addr().String() {
		return errLAN
	}
	if _, err = socket.Write([]byte{'A'}); err != nil {
		return errHelper
	}
	var status [1]byte
	if _, err = io.ReadFull(socket, status[:]); err != nil || status[0] != 'R' {
		return configError(status[0])
	}
	socket.SetDeadline(time.Time{})
	gone := make(chan struct{})
	go func() { socket.Read(status[:]); close(gone) }()
	if !g.routesInstalled(ep, lan) {
		return errRoute
	}
	// A successful handshake alone does not prove that the OS packet path works.
	probe, stopProbe := context.WithTimeout(g.ctx, 6*time.Second)
	ok := gatewayResponds(probe)
	stopProbe()
	if !ok {
		return errors.New("未能通过系统 TUN 访问服务端测试页，已断开连接。")
	}
	g.set("active", name, "")
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-g.ctx.Done():
			return nil
		case <-gone:
			return errors.New("TUN 网络组件已退出，已断开连接。")
		case <-tick.C:
			if !g.routesInstalled(ep, lan) {
				return errRoute
			}
			if time.Now().Unix()-g.session.Status().Handshake[0] > 210 {
				return errors.New("与服务端的连接已中断，系统 TUN 已关闭。")
			}
		}
	}
}

func (g *Global) routesInstalled(ep netip.Addr, lan netip.Prefix) bool {
	if routeSource(ep.String()) != lan.Addr().String() || routeSource(gateway) != g.address {
		return false
	}
	for _, addr := range routeSamples {
		if routeSource(addr) != g.address {
			return false
		}
	}
	return true
}

func (g *Global) Check() bool {
	if g.State().Phase != "active" {
		return false
	}
	ctx, cancel := context.WithTimeout(g.ctx, 6*time.Second)
	defer cancel()
	// Use the system resolver and require the private answer. Never follow a
	// redirect, system proxy, or unexpected result from a different resolver.
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", "harbor.test.")
	if err != nil || len(ips) != 1 || ips[0].Unmap() != gatewayIP || routeSource(gateway) != g.address {
		return false
	}
	return gatewayResponds(ctx)
}

func gatewayResponds(ctx context.Context) bool {
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+gateway+"/", nil)
	req.Host = "harbor.test"
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	return err == nil && resp.StatusCode == 200 && string(b) == "Harbor VPN connected\n"
}
