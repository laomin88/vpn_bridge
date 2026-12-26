package piranha

import (
	"context"
	"errors"
	"golang.zx2c4.com/wireguard/tun/netstack"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func mustRules(t *testing.T, text string) *Policy {
	t.Helper()
	p, e := ParseRules(text)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func TestRules(t *testing.T) {
	p := mustRules(t, `# order
domain, BLOCK.example.CN , reject
DOMAIN-SUFFIX,example.cn,DIRECT
DOMAIN-KEYWORD,news,PROXY
IP-CIDR,10.0.0.0/8,DIRECT
MATCH,REJECT`)
	for dest, want := range map[string]string{
		"block.example.cn.": "REJECT", "Example.CN": "DIRECT", "x.example.cn": "DIRECT", "dailynews.org": "PROXY",
		"harbor.test": "PROXY", "10.66.0.1": "PROXY", "10.66.0.2": "DIRECT", "192.168.1.1": "REJECT",
	} {
		if got := p.Preview(dest); got != want {
			t.Errorf("%s: %s", dest, got)
		}
	}
	if p.match("badexample.cn", netip.MustParseAddr("1.1.1.1")) != reject {
		t.Fatal("missing suffix boundary")
	}
	if mustRules(t, "DOMAIN,site.org,DIRECT").Preview("othersite.org") != "PROXY" {
		t.Fatal("implicit default")
	}
	if mustRules(t, previousRules).Preview("www.google.com") != "PROXY" {
		t.Fatal("private ranges should not prevent domain preview")
	}
	if mustRules(t, "IP-CIDR,1.1.1.0/24,REJECT").Preview("example.org") != "需解析 IP 后判断" {
		t.Fatal("public ranges require resolution")
	}
	if mustRules(t, DefaultRules).Preview("abc.cn") != "DIRECT" {
		t.Fatal("template")
	}
	for _, bad := range []string{"", "# comment", "DOMAIN,*,DIRECT", "DOMAIN-SUFFIX,,DIRECT", "DOMAIN,x y,REJECT", "IP-CIDR,192.168.1.2/24,PROXY", "IP-CIDR,::/0,DIRECT", "GEOIP,JP,DIRECT", "DOMAIN,google.com,ANY", "MATCH,foo,DIRECT", "MATCH,PROXY\nMATCH,DIRECT", "MATCH,PROXY\x00", "DOMAIN,x,REJECT\nIP-CIDR,1.2.3.4,DIRECT", strings.Repeat("DOMAIN,foo,DIRECT\n", 513)} {
		if _, e := ParseRules(bad); e == nil {
			t.Errorf("accepted %.36s", bad)
		}
	}
}
func TestRouteNoFallback(t *testing.T) {
	var directCount, tunnelCount, lookups int
	r := router{policy: mustRules(t, "DOMAIN,blocked.test,REJECT\nIP-CIDR,1.0.0.0/8,PROXY\nMATCH,DIRECT"),
		lookup: func(context.Context, string) ([]string, error) { lookups++; return []string{"1.1.1.1", "8.8.8.8"}, nil },
		tunnel: func(context.Context, string, string) (net.Conn, error) { tunnelCount++; return nil, io.EOF },
		direct: func(context.Context, string, string) (net.Conn, error) {
			directCount++
			return nil, io.ErrUnexpectedEOF
		}}
	dial := func(address string, expected error) {
		t.Helper()
		if _, e := r.dialHTTP(context.Background(), "tcp", address); !errors.Is(e, expected) {
			t.Fatal(address, e)
		}
	}
	dial("blocked.test:443", errBlocked)
	dial("127.0.0.1:80", errBlocked)
	dial("169.254.169.254:80", errBlocked)
	dial("example.test:443", io.EOF)
	if directCount != 0 || tunnelCount != 1 || lookups != 1 {
		t.Fatal("unexpected DNS or failover", directCount, tunnelCount, lookups)
	}
	dial("8.8.8.8:80", io.ErrUnexpectedEOF)
	if directCount != 1 {
		t.Fatal("missing direct dial")
	}
	r.policy = nil
	dial("8.8.8.8:80", io.EOF)
	if directCount != 1 || tunnelCount != 2 {
		t.Fatal("global bypassed tunnel")
	}
}

// Use local sockets for DIRECT, and an actual WireGuard gateway for PROXY.
// Both domains resolve to the same address. A shared-IP cache would mix them.
func routeFixtures(t *testing.T) dialFunc {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "direct") }))
	t.Cleanup(server.Close)
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "203.0.113.9:80" {
			return nil, errBlocked
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
}

const testRules = "DOMAIN,denied.test,REJECT\nDOMAIN,direct.test,DIRECT\nIP-CIDR,203.0.113.10/32,REJECT\nMATCH,PROXY"

func testNames(_ context.Context, host string) ([]string, error) {
	switch host {
	case "direct.test", "remote.test":
		return []string{"203.0.113.9"}, nil
	default:
		return nil, errBlocked
	}
}

func verifyRoutes(t *testing.T, stack *netstack.Net) {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), 8*time.Second)
	defer stop()
	client := http.Client{Transport: &http.Transport{DialContext: stack.DialContext, DisableKeepAlives: true}, Timeout: 4 * time.Second}
	for _, name := range []string{"direct.test", "remote.test", "direct.test"} {
		res, e := client.Get("http://" + name + "/")
		if e != nil {
			t.Fatal(e)
		}
		data, e := io.ReadAll(res.Body)
		res.Body.Close()
		want := "forwarded"
		if name == "direct.test" {
			want = "direct"
		}
		if e != nil || string(data) != want {
			t.Fatal(name, string(data), e)
		}
	}
	for _, addr := range []string{"denied.test:80", "203.0.113.10:80"} {
		if c, e := stack.DialContext(ctx, "tcp4", addr); e == nil {
			c.Close()
			t.Fatal("rejection failed", addr)
		}
	}
}
