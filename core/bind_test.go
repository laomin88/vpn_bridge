package piranha

import (
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

func TestLANReplyPath(t *testing.T) {
	for _, ingress := range []bool{false, true} {
		name := "default"
		if ingress {
			name = "ingress"
		}
		t.Run(name, func(t *testing.T) {
			b := &lanBind{prefix: netip.MustParsePrefix("127.0.0.1/8")}
			rx, port, err := b.open(0, ingress)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			if _, err := b.ParseEndpoint("192.168.1.10:1234"); err == nil {
				t.Fatal("accepted a peer outside the selected LAN")
			}
			c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(port)})
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			deadline := time.Now().Add(3 * time.Second)
			c.SetDeadline(deadline)
			b.socket.Load().SetDeadline(deadline)
			if _, err := c.Write([]byte("hello")); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, 64)
			sizes, peers := make([]int, 1), make([]conn.Endpoint, 1)
			if n, err := rx[0]([][]byte{buf}, sizes, peers); n != 1 || err != nil || string(buf[:sizes[0]]) != "hello" {
				t.Fatalf("receive: n=%d err=%v", n, err)
			}
			peer := peers[0].(*lanEndpoint)
			if (len(peer.reply) > 0) != ingress {
				t.Fatal("unexpected interface control data on reply")
			}
			if err := b.Send([][]byte{[]byte("ok")}, peer); err != nil {
				t.Fatal(err)
			}
			if n, err := c.Read(buf); err != nil || string(buf[:n]) != "ok" {
				t.Fatalf("reply: n=%d err=%v", n, err)
			}
			peer.AddrPort = netip.MustParseAddrPort("192.168.1.10:1234")
			if err := b.Send([][]byte{[]byte("test")}, peer); !errors.Is(err, conn.ErrWrongEndpointType) {
				t.Fatal("allowed a reply to leave the selected LAN")
			}
		})
	}
}
