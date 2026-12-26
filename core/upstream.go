package piranha

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
)

// Use the same cancellable packet queue as the gateway. A notification
// callback that sends to a separate channel can race with closing that channel
// when TCP emits its last reset. link.Close waits for stack workers instead.
func (l *link) dialIP(ctx context.Context, network, address string) (net.Conn, error) {
	dst, err := netip.ParseAddrPort(address)
	if err != nil || !dst.Addr().Is4() || dst.Port() == 0 {
		return nil, errBlocked
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if l.ctx.Err() != nil {
		return nil, net.ErrClosed
	}
	remote := tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4(dst.Addr().As4()), Port: dst.Port()}
	switch network {
	case "tcp4":
		return gonet.DialContextTCP(ctx, l.stack, remote, ipv4.ProtocolNumber)
	case "udp4":
		return gonet.DialUDP(l.stack, nil, &remote, ipv4.ProtocolNumber)
	}
	return nil, net.UnknownNetworkError(network)
}

// A single TCP query to the authenticated Harbor gateway. The stream carries
// one question, so host DNS search paths and local DNS fallback never apply.
func (l *link) lookupHost(ctx context.Context, host string) ([]string, error) {
	name, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return nil, err
	}
	question := dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}
	query := dnsmessage.Message{Header: dnsmessage.Header{ID: 1, RecursionDesired: true}, Questions: []dnsmessage.Question{question}}
	data, err := query.Pack()
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	conn, err := l.dialIP(ctx, "tcp4", gateway+":53")
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	request := binary.BigEndian.AppendUint16(nil, uint16(len(data)))
	if _, err := conn.Write(append(request, data...)); err != nil {
		return nil, err
	}
	var size [2]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint16(size[:])
	if n == 0 || n > 4096 {
		return nil, errors.New("DNS 回复长度无效")
	}
	data = make([]byte, n)
	if _, err := io.ReadFull(conn, data); err != nil {
		return nil, err
	}
	var reply dnsmessage.Message
	if reply.Unpack(data) != nil || !reply.Response || reply.ID != query.ID || reply.Truncated || len(reply.Questions) != 1 || reply.Questions[0] != question {
		return nil, errors.New("DNS 回复无效")
	}
	if reply.RCode != dnsmessage.RCodeSuccess {
		return nil, &net.DNSError{Err: reply.RCode.String(), Name: host, IsNotFound: reply.RCode == dnsmessage.RCodeNameError}
	}
	var ips []string
	for _, a := range reply.Answers {
		if v, ok := a.Body.(*dnsmessage.AResource); ok && a.Header.Class == dnsmessage.ClassINET && strings.EqualFold(a.Header.Name.String(), name.String()) {
			ips = append(ips, netip.AddrFrom4(v.A).String())
		}
	}
	if len(ips) == 0 {
		return nil, &net.DNSError{Name: host, Err: "no IPv4 address", IsNotFound: true}
	}
	return ips, nil
}
