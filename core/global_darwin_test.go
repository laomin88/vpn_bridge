//go:build darwin && !ios

package piranha

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

// Exercise framing, WireGuard, the default /0 allowed IP set and return path
// without administrator rights or a change to the machine's network settings.
func TestGlobalPacketFlow(t *testing.T) {
	for _, peer := range []int{MacPeer, peerCount} {
		t.Run(peerIP(peer), func(t *testing.T) { testGlobalPeer(t, peer, nil) })
	}
}
func TestGlobalPacketRules(t *testing.T) {
	testGlobalPeer(t, MacPeer, mustRules(t, testRules))
}
func testGlobalPeer(t *testing.T, peer int, policy *Policy) {
	c, server := gatewayWithSecret(t, secondMacSecret(t))
	text, _ := c.MobileProfile(peer)
	p, _, err := ParseMac(strings.Replace(text, "127.0.0.1", "192.168.0.1", 1))
	if err != nil {
		t.Fatal(err)
	}
	p.settings = strings.Replace(p.settings, "192.168.0.1", "127.0.0.1", 1)
	g, err := globalWithPolicy(p, c.network, policy, routeFixtures(t))
	if err != nil {
		t.Fatal(err)
	}
	defer g.session.Close()
	defer g.cancel()
	if policy != nil {
		g.session.bridge.routes.lookup = testNames
	}
	if err = g.waitForHandshake(); err != nil {
		t.Fatal(err)
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range pair {
		if err := unix.SetNonblock(fd, true); err != nil {
			t.Fatal(err)
		}
	}
	flow := os.NewFile(uintptr(pair[0]), "kernel")
	defer flow.Close()
	if err = g.link.attach(os.NewFile(uintptr(pair[1]), "utun")); err != nil {
		t.Fatal(err)
	}
	tap, stack, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr(g.address)}, []netip.Addr{gatewayIP}, mtu)
	if err != nil {
		t.Fatal(err)
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		b := make([]byte, 2048)
		for {
			n, e := flow.Read(b)
			if e != nil {
				return
			}
			if n < 5 || string(b[:4]) != "\x00\x00\x00\x02" {
				t.Error("invalid AF_INET header")
				return
			}
			if _, e = tap.Write([][]byte{b[4:n]}, 0); e != nil {
				return
			}
		}
	}()
	go func() {
		b := make([]byte, 2048)
		b[3] = unix.AF_INET
		sizes := make([]int, 1)
		for {
			if _, e := tap.Read([][]byte{b}, sizes, 4); e != nil {
				return
			}
			if _, e := flow.Write(b[:sizes[0]+4]); e != nil {
				return
			}
		}
	}()
	defer func() { flow.Close(); <-drained; tap.Close() }()
	// A non-IPv4 frame must not terminate the read loop.
	flow.Write([]byte{0, 0, 0, unix.AF_INET6, 0x60})
	verifyHTTP(t, &http.Client{Transport: &http.Transport{DialContext: stack.DialContext, DisableKeepAlives: true}, Timeout: 10 * time.Second})
	// The responder records a completed handshake on the first authenticated
	// transport packet, which can arrive after the initiator reports success.
	if status := server.Status(); !status.ActivePeers[peer] || status.ConnectedDevices != 1 {
		t.Fatalf("missing Mac peer after data transfer: %+v", status)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	udp, err := stack.DialContext(ctx, "udp4", "203.0.113.9:1234")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	udp.SetDeadline(time.Now().Add(5 * time.Second))
	data := []byte("Harbor TUN")
	if _, err = udp.Write(data); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(data))
	if _, err = io.ReadFull(udp, buf); err != nil || string(buf) != string(data) {
		t.Fatal("UDP echo", err)
	}
	if policy != nil {
		verifyRoutes(t, stack)
	}
	if g.Status().Received == 0 || g.Status().Sent == 0 {
		t.Fatal("missing counters")
	}
}

func TestGlobalCancelBeforeRoutes(t *testing.T) {
	c := testConfig(t)
	text, _ := c.MobileProfile(MacPeer)
	p, _, _ := ParseMac(strings.Replace(text, "127.0.0.1", "192.168.0.1", 1))
	p.settings = strings.Replace(p.settings, "192.168.0.1", "127.0.0.1", 1)
	g, err := newGlobal(p, c.network)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(g.done)
		defer g.session.Close()
		if g.waitForHandshake() != context.Canceled {
			t.Error("not cancelled")
		}
	}()
	g.Close()
	if g.Status().Running {
		t.Fatal("still running")
	}
}

func TestHelperIntegrity(t *testing.T) {
	// Use a harmless stand-in and the unprivileged shell. Both source path and
	// socket names include metacharacters to check quoting and the digest gate.
	old := helperSHA
	defer func() { helperSHA = old }()
	dir := t.TempDir()
	tool := filepath.Join(dir, "test ' tool $x")
	socket := filepath.Join(dir, "quoted ' argument")
	content := []byte("#!/bin/sh\nprintf '%s' \"$1\"\n")
	helperSHA = fmt.Sprintf("%x", sha256.Sum256(content))
	if err := os.WriteFile(tool, content, 0600); err != nil {
		t.Fatal(err)
	}
	script, err := adminCommand(tool, socket)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("/bin/sh", "-c", script).CombinedOutput()
	if err != nil || string(out) != socket {
		t.Fatalf("helper test %s %s", out, err)
	}
	if err = os.WriteFile(tool, []byte("#!/bin/sh\nexit 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = adminCommand(tool, socket); err == nil {
		t.Fatal("changed tool accepted")
	}
	if err = exec.Command("/bin/sh", "-c", script).Run(); err == nil {
		t.Fatal("substitution accepted")
	}
}
