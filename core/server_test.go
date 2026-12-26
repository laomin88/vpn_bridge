package piranha

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

func testConfig(t *testing.T) *Config {
	return configWithSecret(t, Generate())
}

func configWithSecret(t *testing.T, secret string) *Config {
	t.Helper()
	c, err := Configure("127.0.0.1/8", 51820, secret)
	if err != nil {
		t.Fatal(err)
	}
	// Keep test traffic on the local loopback interface.
	sock, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c.port = uint16(sock.LocalAddr().(*net.UDPAddr).Port)
	sock.Close()
	return c
}

func TestConfig(t *testing.T) {
	secret := Generate()
	for _, host := range []string{"192.168.42.1/24", "10.0.2.15/24", "172.20.10.1/28"} {
		c, err := Configure(host, 51820, secret)
		if err != nil {
			t.Fatal(err)
		}
		profile, err := c.Profile(0)
		if err != nil || !strings.Contains(profile, "server: "+strings.Split(host, "/")[0]+"\n") {
			t.Fatalf("bad endpoint for %s", host)
		}
		profile, err = c.Profile(IOSPeer)
		if err != nil || !strings.Contains(profile, "Endpoint = "+c.network.Addr().String()+":51820\n") {
			t.Fatalf("bad WireGuard endpoint for %s", host)
		}
	}
	for _, host := range []string{"127.0.0.2/8", "0.0.0.0/0", "::1/128", "192.168.1.1/0", "192.168.1.1/15", "172.16.1.1/11", "8.8.8.8/24"} {
		if _, err := Configure(host, 51820, secret); err == nil {
			t.Errorf("accepted %s", host)
		}
	}
	for _, addr := range []string{"10.1.1.1", "192.168.1.1", "127.0.0.1", "0.0.0.0", "169.254.169.254", "100.64.1.1", "224.0.0.1", "198.18.0.1", "::1"} {
		if public(netip.MustParseAddr(addr)) {
			t.Errorf("allowed private/reserved address %s", addr)
		}
	}
	cfg := testConfig(t)
	for i, name := range names {
		profile, err := cfg.Profile(i)
		if err != nil {
			t.Fatal(err)
		}
		enc := base64.StdEncoding.EncodeToString
		for j, key := range cfg.keys {
			if strings.Contains(profile, enc(key.Bytes())) != (i+1 == j) {
				t.Fatalf("%s: unexpected private key selection", name)
			}
		}
		fields := []string{name, "ip: " + peerIP(i), enc(cfg.keys[0].PublicKey().Bytes()), "proxy-groups:\n  - name: Harbor\n    type: select", "      - Harbor-WireGuard", "MATCH,Harbor"}
		if i == IOSPeer {
			fields = []string{"[Interface]\nPrivateKey = ", "Address = 10.66.0.5/32", "DNS = 10.66.0.1", "MTU = 1280", "[Peer]\nPublicKey = " + enc(cfg.keys[0].PublicKey().Bytes()), "AllowedIPs = 0.0.0.0/0", "PersistentKeepalive = 25"}
		}
		for _, required := range fields {
			if !strings.Contains(profile, required) {
				t.Fatalf("%s missing %q", name, required)
			}
		}
	}
	if _, err := cfg.Profile(peerCount); err == nil {
		t.Fatal("accepted unknown peer")
	}
}

func TestUpgradeSecret(t *testing.T) {
	raw, _ := base64.StdEncoding.DecodeString(Generate())
	for _, old := range [][]byte{raw[:96], raw[:128], raw[:160]} {
		upgraded, err := UpgradeSecret(base64.StdEncoding.EncodeToString(old))
		if err != nil {
			t.Fatal(err)
		}
		current, err := base64.StdEncoding.DecodeString(upgraded)
		if err != nil || len(current) != keyCount*keySize || !bytes.HasPrefix(current, old) {
			t.Fatal("lost old credentials")
		}
		if again, err := UpgradeSecret(upgraded); err != nil || again != upgraded {
			t.Fatal("upgrade changed a current key")
		}
	}
	for _, invalid := range []string{"", "corrupt", base64.StdEncoding.EncodeToString(raw[:64]), base64.StdEncoding.EncodeToString(raw[:129])} {
		if value, err := UpgradeSecret(invalid); err == nil || value != "" {
			t.Fatal("accepted damaged bundle")
		}
	}
}
func TestRestart(t *testing.T) {
	c := testConfig(t)
	for range 3 {
		s, err := c.Start()
		if err != nil {
			t.Fatal(err)
		}
		if other, err := c.Start(); err == nil {
			other.Close()
			t.Fatal("port conflict went unnoticed")
		}
		s.Close()
	}
}

func testGateway(t *testing.T) (*Config, *Server) {
	return gatewayWithSecret(t, Generate())
}
func gatewayWithSecret(t *testing.T, secret string) (*Config, *Server) {
	t.Helper()
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "forwarded") }))
	t.Cleanup(httpServer.Close)
	echo, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { echo.Close() })
	go func() {
		var buf [2048]byte
		for {
			n, from, err := echo.ReadFrom(buf[:])
			if err != nil {
				return
			}
			echo.WriteTo(buf[:n], from)
		}
	}()
	c := configWithSecret(t, secret)
	link, err := newLink()
	if err != nil {
		t.Fatal(err)
	}
	// Route documentation IPs to local fixtures. No Internet access is needed.
	link.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		switch network + " " + address {
		case "tcp4 203.0.113.9:80":
			address = httpServer.Listener.Addr().String()
		case "udp4 203.0.113.9:1234":
			address = echo.LocalAddr().String()
		default:
			return nil, fmt.Errorf("unexpected destination %s", address)
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	s, err := c.start(link)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return c, s
}

func verifyHTTP(t *testing.T, client *http.Client) {
	t.Helper()
	for _, pair := range [][2]string{{"http://harbor.test/", "Harbor VPN connected"}, {"http://203.0.113.9/", "forwarded"}} {
		resp, err := client.Get(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if pair[0] == "http://harbor.test/" && resp.ContentLength != int64(len(data)) {
			t.Fatalf("test page lacks a valid Content-Length: %d", resp.ContentLength)
		}
		if err != nil || strings.TrimSpace(string(data)) != pair[1] {
			t.Fatalf("GET %s: %s %q %v", pair[0], resp.Status, data, err)
		}
	}
}

// Configure a userspace client from the actual exported .conf fields, without
// changing the host's routes or requiring VPN permissions.
func startPeer(t *testing.T, c *Config, i int) *netstack.Net {
	t.Helper()
	addr, dns, size := netip.MustParseAddr(peerIP(i)), gatewayIP, mtu
	settings := fmt.Sprintf("private_key=%x\npublic_key=%x\nendpoint=127.0.0.1:%d\nallowed_ip=0.0.0.0/0\n", c.keys[i+1].Bytes(), c.keys[0].PublicKey().Bytes(), c.port)
	if i == IOSPeer {
		profile, err := c.Profile(i)
		if err != nil {
			t.Fatal(err)
		}
		fields := map[string]string{}
		for line := range strings.Lines(profile) {
			line = strings.TrimSpace(line)
			if line == "" || line == "[Interface]" || line == "[Peer]" {
				continue
			}
			k, v, ok := strings.Cut(line, " = ")
			if !ok || fields[k] != "" {
				t.Fatal("invalid WireGuard field")
			}
			fields[k] = v
		}
		addr = netip.MustParsePrefix(fields["Address"]).Addr()
		dns = netip.MustParseAddr(fields["DNS"])
		size, err = strconv.Atoi(fields["MTU"])
		if err != nil {
			t.Fatal(err)
		}
		priv, err := base64.StdEncoding.DecodeString(fields["PrivateKey"])
		if err != nil {
			t.Fatal(err)
		}
		pub, err := base64.StdEncoding.DecodeString(fields["PublicKey"])
		if err != nil {
			t.Fatal(err)
		}
		settings = fmt.Sprintf("private_key=%x\npublic_key=%x\nendpoint=%s\nallowed_ip=%s\npersistent_keepalive_interval=%s\n", priv, pub, fields["Endpoint"], fields["AllowedIPs"], fields["PersistentKeepalive"])
	}
	tun, n, err := netstack.CreateNetTUN([]netip.Addr{addr}, []netip.Addr{dns}, size)
	if err != nil {
		t.Fatal(err)
	}
	client := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, "peer: "))
	t.Cleanup(client.Close)
	if err := client.IpcSet(settings); err != nil {
		t.Fatal(err)
	}
	if err := client.Up(); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestConnectedDevices(t *testing.T) {
	const now = 1000
	s := Stats{Running: true, Handshake: [maxPeers]int64{now, now - 179, now - 180, 0}}
	s.updatePeerActivity(now)
	if s.ConnectedDevices != 2 || s.ActivePeers != [maxPeers]bool{true, true, false, false} {
		t.Fatalf("unexpected device activity: %+v", s)
	}
	s.updatePeerActivity(now + 1)
	if s.ConnectedDevices != 1 || !s.ActivePeers[0] || s.ActivePeers[1] {
		t.Fatalf("expired handshake still counted: %+v", s)
	}
	s.Running = false
	s.updatePeerActivity(now + 1)
	if s.ConnectedDevices != 0 || s.ActivePeers != [maxPeers]bool{} {
		t.Fatalf("stopped server still has active devices: %+v", s)
	}
}

func TestTunnel(t *testing.T) {
	c, s := testGateway(t)
	if s.Status().ConnectedDevices != 0 {
		t.Fatal("unused profiles counted as connections")
	}
	for i := range names {
		n := startPeer(t, c, i)
		verifyHTTP(t, &http.Client{Transport: &http.Transport{DialContext: n.DialContext, DisableKeepAlives: true}, Timeout: 5 * time.Second})
		udp, err := n.Dial("udp4", "203.0.113.9:1234")
		if err != nil {
			t.Fatal(err)
		}
		for _, msg := range []string{"hello", "second datagram"} {
			// Give each datagram its own deadline, including under -race.
			udp.SetDeadline(time.Now().Add(10 * time.Second))
			if _, err := io.WriteString(udp, msg); err != nil {
				t.Fatal(err)
			}
			data := make([]byte, 128)
			read, err := udp.Read(data)
			if err != nil || string(data[:read]) != msg {
				t.Fatalf("UDP echo: %q %v", data[:read], err)
			}
		}
		udp.Close()
		if stat := s.Status(); stat.Handshake[i] == 0 || stat.Received == 0 || stat.Sent == 0 {
			t.Fatalf("invalid stats: %+v", stat)
		} else if !stat.ActivePeers[i] || stat.ConnectedDevices != i+1 {
			t.Fatalf("expected %d active identities, got %+v", i+1, stat)
		}
	}
}

func TestMihomo(t *testing.T) {
	binary := os.Getenv("MIHOMO")
	if binary == "" {
		t.Skip("set MIHOMO to the mihomo executable for the interoperability test")
	}
	c, s := testGateway(t)
	for i := range names {
		if i == IOSPeer {
			n := startPeer(t, c, i)
			verifyHTTP(t, &http.Client{Transport: &http.Transport{DialContext: n.DialContext, DisableKeepAlives: true}, Timeout: 8 * time.Second})
			continue
		}
		dir := t.TempDir()
		profile, _ := c.Profile(i)
		var listener net.Listener
		for {
			l, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			u, err := net.ListenPacket("udp4", l.Addr().String())
			if err == nil {
				u.Close()
				listener = l
				break
			}
			l.Close()
		}

		addr := listener.Addr().String()
		port := listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		profile = strings.Replace(profile, "mixed-port: 7890", "mixed-port: "+strconv.Itoa(port), 1)
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(profile), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(binary, "-d", dir)
		var logs bytes.Buffer
		cmd.Stdout = &logs
		cmd.Stderr = &logs
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cmd.Process.Kill()
			cmd.Wait()
			if t.Failed() {
				t.Log(logs.String())
			}
		})
		for range 100 {
			check, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
			if err == nil {
				check.Close()
				// The mixed listener opens before Mihomo activates its rules.
				time.Sleep(120 * time.Millisecond)
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		proxy, _ := url.Parse("http://" + addr)
		// Desktop clients normally keep the mixed proxy connection alive.
		transport := &http.Transport{Proxy: http.ProxyURL(proxy)}
		t.Cleanup(transport.CloseIdleConnections)
		verifyHTTP(t, &http.Client{Transport: transport, Timeout: 8 * time.Second})
		if s.Status().Handshake[i] == 0 {
			t.Fatal("no handshake for " + names[i])
		}
	}
	// This fixture creates one peer per platform. Extra device slots are unused.
	status := s.Status()
	for i, name := range names {
		if status.Handshake[i] == 0 || !status.ActivePeers[i] {
			t.Fatal("no active handshake for " + name)
		}
	}
	if status.ConnectedDevices != len(names) {
		t.Fatalf("expected %d connected devices, got %d", len(names), status.ConnectedDevices)
	}
}
