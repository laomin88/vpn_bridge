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
)

// The client asks the phone for IPv4 answers over WireGuard. The system
// resolver owns upstream DNS selection, including cellular network changes.
type dnsLookup func(context.Context, string) ([]netip.Addr, error)

func (l *link) serveDNS(ctx context.Context, client net.Conn) {
	buf := make([]byte, 4096)
	for {
		client.SetDeadline(time.Now().Add(15 * time.Second))
		n, err := client.Read(buf)
		if err != nil {
			return
		}
		reply := l.answer(ctx, buf[:n])
		if reply != nil {
			if _, err := client.Write(reply); err != nil {
				return
			}
		}
	}
}
func (l *link) answer(ctx context.Context, query []byte) []byte {
	var msg dnsmessage.Message
	if msg.Unpack(query) != nil || msg.Response || msg.OpCode != 0 || len(msg.Questions) != 1 {
		return nil
	}
	q := msg.Questions[0]
	out := dnsmessage.Message{Header: dnsmessage.Header{ID: msg.ID, Response: true, RecursionAvailable: true, RecursionDesired: msg.RecursionDesired}, Questions: msg.Questions}
	if q.Type == dnsmessage.TypeA && q.Class == dnsmessage.ClassINET {
		ips := []netip.Addr{gatewayIP}
		if !strings.EqualFold(q.Name.String(), "harbor.test.") {
			lookup, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			var err error
			if l.ruleLookup != nil {
				ips, err = l.ruleLookup(lookup, q.Name.String())
			} else {
				ips, err = net.DefaultResolver.LookupNetIP(lookup, "ip4", q.Name.String())
			}
			var dnsErr *net.DNSError
			if err != nil {
				out.RCode = dnsmessage.RCodeServerFailure
				if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
					out.RCode = dnsmessage.RCodeNameError
				}
			}
		}
		ttl := uint32(60)
		if l.ruleLookup != nil {
			ttl = 1
		}
		for _, ip := range ips {
			if !ip.Is4() {
				continue
			}
			out.Answers = append(out.Answers, dnsmessage.Resource{
				Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, Type: q.Type, TTL: ttl},
				Body:   &dnsmessage.AResource{A: ip.As4()},
			})
			if len(out.Answers) == 8 {
				break
			}
		}
	}
	b, _ := out.Pack()
	return b
}

// Use a stream for the desktop resolver so that the first DNS request can
// survive packet loss while a new WireGuard session is being established.
func (l *link) serveTCPDNS(ctx context.Context, client net.Conn) {
	var size [2]byte
	for {
		client.SetDeadline(time.Now().Add(15 * time.Second))
		if _, err := io.ReadFull(client, size[:]); err != nil {
			return
		}
		n := binary.BigEndian.Uint16(size[:])
		if n > 4096 || n == 0 {
			return
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(client, data); err != nil {
			return
		}
		response := l.answer(ctx, data)
		if response == nil {
			return
		}
		binary.BigEndian.PutUint16(size[:], uint16(len(response)))
		if _, err := client.Write(append(size[:], response...)); err != nil {
			return
		}
	}
}
