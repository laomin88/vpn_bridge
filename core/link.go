package piranha

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/tun"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
)

// link is an in-memory TUN between wireguard-go and gVisor. Only decrypted,
// peer-authorized IP packets reach the stack. It never changes phone routes.
type link struct {
	ruleLookup dnsLookup
	ctx        context.Context
	cancel     context.CancelFunc
	endpoint   *channel.Endpoint
	stack      *stack.Stack
	events     chan tun.Event
	slots      chan struct{}
	once       sync.Once
	dial       func(context.Context, string, string) (net.Conn, error)
}

func newLink() (*link, error) { return newStack(netip.Addr{}) }

// A client has one assigned address. A forwarding stack accepts arbitrary
// destinations and passes each flow through the gateway or client policy.
func newStack(client netip.Addr) (*link, error) {
	ctx, cancel := context.WithCancel(context.Background())
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	l := &link{ctx: ctx, cancel: cancel, endpoint: channel.New(512, mtu, ""), stack: s,
		events: make(chan tun.Event), slots: make(chan struct{}, 384),
		dial: (&net.Dialer{Timeout: 10 * time.Second}).DialContext}
	ops := []func() tcpip.Error{func() tcpip.Error { return s.CreateNIC(1, l.endpoint) }}
	if client.Is4() {
		sack := tcpip.TCPSACKEnabled(true)
		addr := tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: tcpip.AddrFrom4(client.As4()).WithPrefix()}
		ops = append(ops, func() tcpip.Error { return s.SetTransportProtocolOption(tcp.ProtocolNumber, &sack) },
			func() tcpip.Error { return s.AddProtocolAddress(1, addr, stack.AddressProperties{}) })
	} else {
		s.SetTransportProtocolHandler(tcp.ProtocolNumber, tcp.NewForwarder(s, 0, 96, l.handleTCP).HandlePacket)
		s.SetTransportProtocolHandler(udp.ProtocolNumber, udp.NewForwarder(s, l.handleUDP).HandlePacket)
		ops = append(ops, func() tcpip.Error { return s.SetPromiscuousMode(1, true) }, func() tcpip.Error { return s.SetSpoofing(1, true) })
	}
	for _, op := range ops {
		if err := op(); err != nil {
			l.Close()
			return nil, fmt.Errorf("网络初始化失败 (%s)", err)
		}
	}
	s.AddRoute(tcpip.Route{Destination: header.IPv4EmptySubnet, NIC: 1})
	return l, nil
}

func (*link) Name() (string, error)      { return "harbor", nil }
func (*link) File() *os.File             { return nil }
func (*link) BatchSize() int             { return 1 }
func (*link) MTU() (int, error)          { return mtu, nil }
func (l *link) Events() <-chan tun.Event { return l.events }
func (l *link) Close() error {
	l.once.Do(func() {
		l.cancel()
		close(l.events)
		l.stack.Destroy()
		l.endpoint.Close()
	})
	return nil
}
func (l *link) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	pkt := l.endpoint.ReadContext(l.ctx)
	if pkt == nil {
		return 0, os.ErrClosed
	}
	defer pkt.DecRef()
	view := pkt.ToView()
	defer view.Release()
	sizes[0] = copy(bufs[0][offset:], view.AsSlice())
	return 1, nil
}
func (l *link) Write(bufs [][]byte, offset int) (int, error) {
	for i, b := range bufs {
		if l.ctx.Err() != nil {
			return i, os.ErrClosed
		}
		if len(b) <= offset || b[offset]>>4 != 4 {
			continue
		}
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(b[offset:])})
		l.endpoint.InjectInbound(ipv4.ProtocolNumber, pkt)
		pkt.DecRef()
	}
	return len(bufs), nil
}

func target(id stack.TransportEndpointID) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4(id.LocalAddress.As4()), id.LocalPort)
}
