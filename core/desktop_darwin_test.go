//go:build darwin && !ios

package piranha

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestMacProfiles(t *testing.T) {
	c, _ := Configure("192.168.20.1/24", 51820, Generate())
	conf, _ := c.MobileProfile(MacPeer)
	yaml, _ := c.Profile(MacPeer)
	for _, text := range []string{conf, yaml, strings.ReplaceAll(yaml, "\n", "\r\n")} {
		profile, converted, err := ParseMac(text)
		if err != nil || profile.Address != "10.66.0.2" || converted != yaml {
			t.Fatal("Mac profile conversion failed")
		}
	}
	android, _ := c.MobileProfile(AndroidPeer)
	wrong, _ := c.Profile(1)
	for _, bad := range []string{android, wrong, yaml + "script: bad\n", strings.Replace(yaml, "192.168.20.1", "8.8.8.8", 1), conf + "MTU = 1290", "https://example.org", yaml + string([]byte{0})} {
		if _, _, err := ParseMac(bad); err == nil {
			t.Fatal("unexpected configuration accepted")
		}
	}
}
func TestMacConnect(t *testing.T) {
	c, server := testGateway(t)
	raw, _ := c.MobileProfile(MacPeer)
	p, _, err := ParseMac(strings.Replace(raw, "127.0.0.1", "192.168.1.2", 1))
	if err != nil {
		t.Fatal(err)
	}
	p.settings = strings.Replace(p.settings, "192.168.1.2", "127.0.0.1", 1)
	d, err := StartDesktop(p, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if !d.Check() {
		t.Fatal("tunnel check failed")
	}
	addr := d.listener.Addr().String()
	endpoint, _ := url.Parse("http://" + addr)
	tr := &http.Transport{Proxy: http.ProxyURL(endpoint)}
	defer tr.CloseIdleConnections()
	verifyHTTP(t, &http.Client{Transport: tr, Timeout: 15 * time.Second})
	conn, err := net.DialTimeout("tcp4", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(8 * time.Second))
	io.WriteString(conn, "CONNECT 203.0.113.9:80 HTTP/1.1\r\nHost: 203.0.113.9:80\r\n\r\nGET / HTTP/1.1\r\nHost: 203.0.113.9\r\nConnection: close\r\n\r\n")
	reader := bufio.NewReader(conn)
	for i := range 2 {
		resp, err := http.ReadResponse(reader, nil)
		if err != nil || resp.StatusCode != 200 {
			t.Fatal("CONNECT forwarding failed", i, err)
		}
		if i == 1 {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if string(body) != "forwarded" {
				t.Fatal("missing payload")
			}
		}
	}
	if server.Status().Handshake[MacPeer] == 0 || d.Status().Handshake[0] == 0 {
		t.Fatal("no Mac handshake")
	}
}

func TestTwoMacs(t *testing.T) {
	secret := secondMacSecret(t)
	c, server := gatewayWithSecret(t, secret)
	var clients []*Desktop
	for _, i := range []int{MacPeer, peerCount} {
		replace := func(raw string) string { return strings.Replace(raw, "127.0.0.1", "192.168.1.2", 1) }
		conf, _ := c.MobileProfile(i)
		yaml, _ := c.Profile(i)
		for _, raw := range []string{conf, yaml} {
			p, converted, err := ParseMac(replace(raw))
			if err != nil || converted != replace(yaml) || p.Address != peerIP(i) {
				t.Fatal("wrong Mac identity", i)
			}
		}
		p, _, _ := ParseMac(replace(conf))
		p.settings = strings.Replace(p.settings, "192.168.1.2", "127.0.0.1", 1)
		client, err := StartDesktop(p, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		clients = append(clients, client)
	}
	for range 2 {
		for i, d := range clients {
			if !d.Check() {
				t.Fatal("test page failed", i)
			}
		}
	}
	s := server.Status()
	if s.ConnectedDevices != 2 || !s.ActivePeers[MacPeer] || !s.ActivePeers[peerCount] {
		t.Fatal("both Macs must stay connected")
	}
}

func TestHotAddRevoke(t *testing.T) {
	base := Generate()
	c, server := gatewayWithSecret(t, base)
	launch := func(c *Config, i int) *Desktop {
		text, _ := c.MobileProfile(i)
		p, _, err := ParseMac(strings.Replace(text, "127.0.0.1", "192.168.20.1", 1))
		if err != nil {
			t.Fatal(err)
		}
		p.settings = strings.Replace(p.settings, "192.168.20.1", "127.0.0.1", 1)
		d, e := StartDesktop(p, 0)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(d.Close)
		if !d.Check() {
			t.Fatal("handshake failed:", i)
		}
		return d
	}
	first := launch(c, 0)
	secret, err := EditDevice(base, "add", "Mac mini", 0)
	if err != nil || server.SyncDevices(secret) != nil {
		t.Fatal("add failed")
	}
	updated, _ := Configure(c.network.String(), int(c.port), secret)
	launch(updated, 4)
	if server.Status().ConnectedDevices != 2 || !first.Check() {
		t.Fatal("add broke first client")
	}
	secret, err = EditDevice(secret, "revoke", "", 4)
	if err != nil || server.SyncDevices(secret) != nil {
		t.Fatal("revoke failed")
	}
	if server.Status().ConnectedDevices != 1 || !first.Check() || server.peerKeys[4] != "" {
		t.Fatal("revoke affected wrong client")
	}
	if got, err := server.dev.IpcGet(); err != nil || strings.Contains(got, peerIP(4)+"/32") {
		t.Fatal("revoked peer still installed")
	}
}

func TestDesktopPolicyHTTPAndConnect(t *testing.T) {
	c, _ := testGateway(t)
	raw, _ := c.MobileProfile(MacPeer)
	profile, _, err := ParseMac(strings.Replace(raw, "127.0.0.1", "192.168.1.2", 1))
	if err != nil {
		t.Fatal(err)
	}
	profile.settings = strings.Replace(profile.settings, "192.168.1.2", "127.0.0.1", 1)
	book, err := OpenRuleBook(t.TempDir(), "IP-CIDR,203.0.113.9/32,PROXY\nMATCH,REJECT")
	if err != nil {
		t.Fatal(err)
	}
	d, err := StartDesktopWithPolicy(profile, 0, book.Live())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		d.Close()
		if book.upstream.Load() != nil {
			t.Error("stale subscription tunnel")
		}
	}()
	if book.upstream.Load() == nil {
		t.Fatal("feed route missing")
	}
	addr := d.listener.Addr().String()
	proxyURL, _ := url.Parse("http://" + addr)
	tr := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	verifyHTTP(t, client)
	resp, err := client.Get("http://203.0.113.10/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 502 {
		t.Fatal("expected an HTTP rejection", resp.StatusCode)
	}
	for address, expected := range map[string]int{"203.0.113.9:80": 200, "203.0.113.10:80": 502, "blocked.test:443": 502} {
		conn, err := net.DialTimeout("tcp4", addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(4 * time.Second))
		io.WriteString(conn, "CONNECT "+address+" HTTP/1.1\r\nHost: "+address+"\r\n\r\n")
		response, err := http.ReadResponse(bufio.NewReader(conn), nil)
		conn.Close()
		if err != nil || response.StatusCode != expected {
			t.Fatal("unexpected CONNECT result", address, err)
		}
	}
	opts := book.current.Load().RuleSettings
	opts.Text = "MATCH,REJECT"
	saveSettings(t, book, opts)
	resp, err = client.Get("http://203.0.113.9/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 502 {
		t.Fatal("HTTP reused old policy")
	}

}

func TestCloseWhileTunneling(t *testing.T) {
	c, _ := testGateway(t)
	raw, _ := c.MobileProfile(MacPeer)
	profile, _, err := ParseMac(strings.Replace(raw, "127.0.0.1", "192.168.1.2", 1))
	if err != nil {
		t.Fatal(err)
	}
	profile.settings = strings.Replace(profile.settings, "192.168.1.2", "127.0.0.1", 1)
	d, err := StartDesktopWithPolicy(profile, 0, mustRules(t, DefaultRules))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	conn, err := net.DialTimeout("tcp4", d.listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(12 * time.Second))
	io.WriteString(conn, "CONNECT 203.0.113.9:80 HTTP/1.1\r\nHost: 203.0.113.9:80\r\n\r\n")
	buf := bufio.NewReader(conn)
	res, err := http.ReadResponse(buf, nil)
	if err != nil || res.StatusCode != 200 {
		t.Fatal("could not establish test connection", err)
	}
	// Leave the request incomplete to keep the TCP session open on shutdown.
	io.WriteString(conn, "GET / HTTP/1.1\r\n")
	d.Close()
	_, err = buf.ReadByte()
	if e, ok := err.(net.Error); err == nil || ok && e.Timeout() {
		t.Fatal("CONNECT client left open", err)
	}
}
