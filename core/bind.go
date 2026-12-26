package piranha

import (
	"net"
	"net/netip"
	"runtime"
	"sync/atomic"

	"golang.org/x/net/ipv4"
	"golang.zx2c4.com/wireguard/conn"
)

// Unlike the default wildcard listener, bind only the chosen Wi-Fi/hotspot
// address. A packet must originate on the selected subnet to reach WireGuard.
type lanBind struct {
	prefix netip.Prefix
	socket atomic.Pointer[net.UDPConn]
}

// Keep the return path with the individual peer, never on the process or
// the forwarding sockets. The latter must still use Android's default VPN.
type lanEndpoint struct {
	conn.StdNetEndpoint
	reply []byte
}

func (b *lanBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	return b.open(port, runtime.GOOS == "android")
}

func (b *lanBind) open(port uint16, replyOnIngress bool) ([]conn.ReceiveFunc, uint16, error) {
	addr := netip.AddrPortFrom(b.prefix.Addr(), port)
	udp, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(addr))
	if err != nil {
		return nil, 0, err
	}
	// Binding a local IP alone doesn't select a route. An Android VPN may
	// cover even the Wi-Fi subnet. Learn the interface from each datagram.
	var control []byte
	if replyOnIngress {
		const flags = ipv4.FlagInterface | ipv4.FlagDst
		if err := ipv4.NewPacketConn(udp).SetControlMessage(flags, true); err != nil {
			udp.Close()
			return nil, 0, err
		}
		control = ipv4.NewControlMessage(flags)
	}
	if !b.socket.CompareAndSwap(nil, udp) {
		udp.Close()
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	receive := func(bufs [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		for {
			n, oobn, _, from, err := udp.ReadMsgUDPAddrPort(bufs[0], control)
			if err != nil {
				return 0, err
			}
			if !b.prefix.Contains(from.Addr()) {
				continue
			}
			peer := &lanEndpoint{StdNetEndpoint: conn.StdNetEndpoint{AddrPort: from}}
			if replyOnIngress {
				var cm ipv4.ControlMessage
				if cm.Parse(control[:oobn]) != nil || cm.IfIndex <= 0 || !cm.Dst.Equal(b.prefix.Addr().AsSlice()) {
					continue
				}
				peer.reply = (&ipv4.ControlMessage{IfIndex: cm.IfIndex, Src: cm.Dst}).Marshal()
			}
			sizes[0] = n
			eps[0] = peer
			return 1, nil
		}
	}
	return []conn.ReceiveFunc{receive}, udp.LocalAddr().(*net.UDPAddr).AddrPort().Port(), nil
}
func (b *lanBind) Close() error {
	if udp := b.socket.Swap(nil); udp != nil {
		return udp.Close()
	}
	return nil
}
func (b *lanBind) Send(bufs [][]byte, ep conn.Endpoint) error {
	udp := b.socket.Load()
	if udp == nil {
		return net.ErrClosed
	}
	peer, ok := ep.(*lanEndpoint)
	if !ok || !b.prefix.Contains(peer.Addr()) {
		return conn.ErrWrongEndpointType
	}
	for _, buf := range bufs {
		if _, _, err := udp.WriteMsgUDPAddrPort(buf, peer.reply, peer.AddrPort); err != nil {
			return err
		}
	}
	return nil
}
func (b *lanBind) ParseEndpoint(s string) (conn.Endpoint, error) {
	addr, err := netip.ParseAddrPort(s)
	if err != nil {
		return nil, err
	}
	if !b.prefix.Contains(addr.Addr()) {
		return nil, conn.ErrWrongEndpointType
	}
	return &lanEndpoint{StdNetEndpoint: conn.StdNetEndpoint{AddrPort: addr}}, nil
}
func (*lanBind) SetMark(uint32) error { return nil }
func (*lanBind) BatchSize() int       { return 1 }
