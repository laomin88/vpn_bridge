package piranha

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

func TestMobileImport(t *testing.T) {
	c, err := Configure("192.168.20.1/24", 51820, Generate())
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{AndroidPeer, IOSPeer} {
		text, err := c.MobileProfile(i)
		if err != nil {
			t.Fatal(err)
		}
		profile, err := ParseClient(strings.ReplaceAll(text, "\n", "\r\n"))
		if err != nil || profile.Address != peerIP(i) || profile.Endpoint != "192.168.20.1:51820" || profile.MTU != 1280 || profile.DNS != gateway {
			t.Fatal("invalid mobile profile")
		}
		ui, _ := json.Marshal(profile)
		for _, key := range c.keys {
			if strings.Contains(string(ui), base64.StdEncoding.EncodeToString(key.Bytes())) {
				t.Fatal("private key in metadata")
			}
		}
		for _, bad := range []string{
			strings.Replace(text, "192.168.20.1", "8.8.8.8", 1),
			strings.Replace(text, "192.168.20.1", "127.0.0.1", 1),
			strings.Replace(text, "DNS = 10.66.0.1", "DNS = 1.1.1.1", 1),
			strings.Replace(text, "PublicKey", "ExtraKey", 1),
			text + "Endpoint = 10.0.2.1:9999\n",
			text + "[Peer]\n", text + "\x00", text + "#" + strings.Repeat("x", 4200),
		} {
			if _, err = ParseClient(bad); err == nil {
				t.Fatal("invalid profile accepted")
			}
		}
	}
}

// Mirror the iOS extension's AF_UNIX packet bridge. Exercise the actual Go
// client with a userspace IP stack in place of system VPN routes.
func TestPacketBridge(t *testing.T) {
	testMobileBridge(t, nil)
}
func TestPacketBridgeRules(t *testing.T) {
	testMobileBridge(t, mustRules(t, testRules))
}
func testMobileBridge(t *testing.T, policy *Policy) {
	c, server := testGateway(t)
	text, err := c.MobileProfile(IOSPeer)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ParseClient(strings.Replace(text, "127.0.0.1", "10.0.2.2", 1))
	if err != nil {
		t.Fatal(err)
	}
	cfg.settings = strings.Replace(cfg.settings, "10.0.2.2", "127.0.0.1", 1)
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	client, err := PrepareWithPolicy(pair[1], cfg, policy)
	unix.Close(pair[1])
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if policy != nil {
		client.bridge.routes.lookup = testNames
		client.bridge.routes.direct = routeFixtures(t)
	}
	if err = unix.SetNonblock(pair[0], true); err != nil {
		t.Fatal(err)
	}
	flow := os.NewFile(uintptr(pair[0]), "packet-flow")
	defer flow.Close()
	if err = client.Activate(cfg); err != nil {
		t.Fatal(err)
	}
	tap, stack, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr(cfg.Address)}, []netip.Addr{gatewayIP}, cfg.MTU)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			b := make([]byte, 2048)
			n, err := flow.Read(b)
			if err != nil {
				return
			}
			if _, err = tap.Write([][]byte{b[:n]}, 0); err != nil {
				return
			}
		}
	}()
	go func() {
		b := make([]byte, 2048)
		sizes := make([]int, 1)
		for {
			if _, err := tap.Read([][]byte{b}, sizes, 0); err != nil {
				return
			}
			if _, err := flow.Write(b[:sizes[0]]); err != nil {
				return
			}
		}
	}()
	defer func() { flow.Close(); <-done; tap.Close() }()
	verifyHTTP(t, &http.Client{Transport: &http.Transport{DialContext: stack.DialContext, DisableKeepAlives: true}, Timeout: 10 * time.Second})
	if policy != nil {
		verifyRoutes(t, stack)
	}
	if client.Status().Handshake[0] == 0 || server.Status().Handshake[IOSPeer] == 0 {
		t.Fatal("missing handshake")
	}
}
