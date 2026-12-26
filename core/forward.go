package piranha

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
}
var gatewayIP = netip.MustParseAddr(gateway)

// A peer can reach the public Internet, not a loopback service, the phone's
// private networks or another peer. The two virtual services stay in-process.
func public(addr netip.Addr) bool {
	if !addr.Is4() || !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}
	for _, p := range reserved {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}
func (l *link) acquire(addr netip.AddrPort, localPort uint16) bool {
	ip := addr.Addr()
	allowed := public(ip) || (ip == gatewayIP && (addr.Port() == localPort || addr.Port() == 53))
	// Private addresses and DNS aliases are only usable on a local client.
	if l.ruleLookup != nil && ip != gatewayIP {
		allowed = allowed || ip.IsPrivate() || aliasSpace.Contains(ip)
	}
	if l.ctx.Err() != nil || addr.Port() == 0 || !allowed {
		return false
	}
	select {
	case l.slots <- struct{}{}:
		return true
	default:
		return false
	}
}
func (l *link) release() { <-l.slots }

func (l *link) handleTCP(r *tcp.ForwarderRequest) {
	dst := target(r.ID())
	if !l.acquire(dst, 80) {
		r.Complete(true)
		return
	}
	defer l.release()
	var upstream net.Conn
	if dst.Addr() != gatewayIP || (l.ruleLookup != nil && dst.Port() == 80) {
		var err error
		upstream, err = l.dial(l.ctx, "tcp4", dst.String())
		if err != nil {
			r.Complete(true)
			return
		}
		defer upstream.Close()
		defer context.AfterFunc(l.ctx, func() { upstream.Close() })()
	}
	var wq waiter.Queue
	ep, err := r.CreateEndpoint(&wq)
	r.Complete(err != nil)
	if err != nil {
		return
	}
	client := gonet.NewTCPConn(&wq, ep)
	defer client.Close()
	if upstream == nil && dst.Port() == 53 {
		l.serveTCPDNS(l.ctx, client)
		return
	}
	if upstream == nil {
		client.SetDeadline(time.Now().Add(5 * time.Second))
		reader := bufio.NewReader(io.LimitReader(client, 8192))
		line, err := reader.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "GET ") {
			return
		}
		for {
			h, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			if h == "\r\n" {
				break
			}
		}
		// Legacy Verge's HTTP proxy can keep the downstream connection alive
		// even when the upstream closes. Delimit the response explicitly.
		const body = "Harbor VPN connected\n"
		fmt.Fprintf(client, "HTTP/1.1 200 OK\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\nCache-Control: no-store\r\n\r\n%s", len(body), body)
		return
	}
	relayTCP(client, upstream)
}

// Preserve half-closes, including servers that respond after receiving EOF.
func relayTCP(a, b net.Conn) {
	done := make(chan struct{}, 2)
	pump := func(dst, src net.Conn) {
		_, err := io.Copy(dst, src)
		if w, ok := dst.(interface{ CloseWrite() error }); ok && err == nil {
			w.CloseWrite()
		} else {
			dst.Close()
		}
		done <- struct{}{}
	}
	go pump(a, b)
	go pump(b, a)
	<-done
	until := time.Now().Add(30 * time.Second)
	a.SetDeadline(until)
	b.SetDeadline(until)
	<-done
}

func (l *link) handleUDP(r *udp.ForwarderRequest) {
	dst := target(r.ID())
	if !l.acquire(dst, 53) {
		return
	}
	var wq waiter.Queue
	ep, err := r.CreateEndpoint(&wq)
	if err != nil {
		l.release()
		return
	}
	client := gonet.NewUDPConn(&wq, ep)
	go func() {
		defer l.release()
		defer client.Close()
		if dst.Addr() == gatewayIP {
			l.serveDNS(l.ctx, client)
			return
		}
		upstream, err := l.dial(l.ctx, "udp4", dst.String())
		if err != nil {
			return
		}
		defer upstream.Close()
		defer context.AfterFunc(l.ctx, func() { upstream.Close() })()
		done := make(chan struct{})
		go func() { copyPackets(client, upstream); client.Close(); close(done) }()
		copyPackets(upstream, client)
		upstream.Close()
		<-done
	}()
}
func copyPackets(dst, src net.Conn) {
	buf := make([]byte, 65535)
	for {
		src.SetReadDeadline(time.Now().Add(90 * time.Second))
		n, err := src.Read(buf)
		if err != nil {
			return
		}
		dst.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := dst.Write(buf[:n]); err != nil {
			return
		}
	}
}
