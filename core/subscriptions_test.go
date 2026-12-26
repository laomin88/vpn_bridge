package piranha

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const inlineExample = `rule-providers:
  office:
    type: inline
    behavior: domain
    payload: ['+.example.cn', '.suffix.org', '*.unit.net']
  special:
    type: inline
    behavior: classical
    payload: ['DOMAIN,check.com','DOMAIN-KEYWORD,news','IP-CIDR,8.8.8.0/24']
rules:
  - RULE-SET,office,DIRECT
  - RULE-SET,special,REJECT,no-resolve
  - GEOIP,private,DIRECT,no-resolve
  - MATCH,Harbor`

func TestMihomoSyntax(t *testing.T) {
	p := mustRules(t, inlineExample)
	for host, want := range map[string]string{"example.cn": "DIRECT", "deep.doc.example.cn": "DIRECT", "suffix.org": "PROXY", "a.suffix.org": "DIRECT", "one.unit.net": "DIRECT", "two.one.unit.net": "PROXY", "check.com": "REJECT", "8.8.8.2": "REJECT", "192.168.0.1": "DIRECT", "10.66.0.1": "PROXY"} {
		if got := p.Preview(host); got != want {
			t.Errorf("%s got %s", host, got)
		}
	}
	for _, s := range []string{"rules: ['MATCH,TYPO']", "rules: []", "rules: ['RULE-SET,x,Harbor']", "rules: ['MATCH,Harbor']\nrules: ['MATCH,REJECT']", "rules: ['NETWORK,quic,Harbor']", "rules: ['GEOSITE,../x,Harbor']", "rules: ['MATCH,Harbor']\n---\nrules: [MATCH,DIRECT]"} {
		if _, e := ParseRules(s); e == nil {
			t.Errorf("accepted %s", s)
		}
	}
	ip := netip.MustParseAddr("1.1.1.1")
	p = mustRules(t, "rules:\n  - IP-CIDR,1.1.1.0/24,DIRECT,no-resolve\n  - MATCH,Harbor")
	if p.match("x.test", ip) != viaTunnel || p.match("", ip) != direct {
		t.Error("no-resolve")
	}
	p = mustRules(t, "IP-CIDR,8.0.0.0/8,REJECT\nIP-CIDR,1.1.1.0/24,DIRECT,no-resolve")
	if p.match("x.test", ip) != direct {
		t.Error("earlier resolution lost")
	}
	p = mustRules(t, "- DST-PORT,80/443/9000-9100,DIRECT\n- NETWORK,udp,REJECT\n- MATCH,Harbor")
	if p.decide("", ip, "tcp4", 9071) != direct || p.decide("", ip, "udp4", 8081) != reject || p.decide("", ip, "tcp4", 8081) != viaTunnel {
		t.Error("flow match")
	}
}
func saveSettings(t *testing.T, b *RuleBook, opt RuleSettings) {
	t.Helper()
	raw, e := json.Marshal(opt)
	if e != nil {
		t.Fatal(e)
	}
	if e = b.Save(string(raw)); e != nil {
		t.Fatal(e)
	}
}
func TestSubscriptionUpdate(t *testing.T) {
	dir := t.TempDir()
	b, e := OpenRuleBook(dir, "DOMAIN,existing.cn,DIRECT\nMATCH,PROXY")
	if e != nil {
		t.Fatal(e)
	}
	b2, e := OpenRuleBook(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(b2.Export(), "MATCH,Harbor") {
		t.Fatal("legacy migration")
	}
	current := time.Unix(2000000, 0)
	b.now = func() time.Time { return current }
	b2.now = b.now
	const root = "https://example.org/policy?token=local-test"
	source := `proxies:
  - {name: phone, type: example, password: discarded}
proxy-groups:
  - {name: 节点选择, type: select, proxies: [phone]}
rule-providers:
  ads:
    behavior: domain
    type: http
    url: https://example.org/test
    interval: 600
rules:
  - RULE-SET,ads,REJECT
  - DOMAIN,example.net,节点选择
  - MATCH,DIRECT`
	calls := map[string]int{}
	name := "one.org"
	b.fetch = func(_ context.Context, spec provider, old feedCache) (feedCache, error) {
		calls[spec.URL]++
		if spec.URL == root {
			return feedCache{Data: []byte(source)}, nil
		}
		if name == "broken" {
			return feedCache{Data: []byte("invalid")}, nil
		}
		if name == "offline" {
			return feedCache{}, errors.New("offline")
		}
		return feedCache{Data: []byte("payload:\n  - '+." + name + "'\n")}, nil
	}
	c := b.current.Load().RuleSettings
	c.URL = root
	live := b.Live()
	saveSettings(t, b, c)
	if live.Preview("a.one.org") != "REJECT" || live.Preview("example.net") != "PROXY" || !strings.Contains(b.Export(), "example.net,Harbor") {
		t.Fatal("wrong group")
	}
	raw, _ := os.ReadFile(b.cacheFile())
	if bytes.Contains(raw, []byte("discarded")) {
		t.Fatal("retained node credential")
	}
	if b.Due() != nil || calls[root] != 1 {
		t.Fatal("early refresh")
	}
	current = current.Add(10 * time.Minute)
	name = "two.org"
	if b.Due() != nil || calls[root] != 1 || calls["https://example.org/test"] != 2 || live.Preview("one.org") != "DIRECT" || live.Preview("two.org") != "REJECT" {
		t.Fatal("provider due")
	}
	if b2.Due() != nil || b2.Live().Preview("two.org") != "REJECT" {
		t.Fatal("shared cache did not reload")
	}
	for _, bad := range []string{"offline", "broken"} {
		name = bad
		if b.Refresh() == nil || live.Preview("two.org") != "REJECT" {
			t.Fatal("lost last known good")
		}
		again, e := OpenRuleBook(dir, "")
		if e != nil || again.Live().Preview("two.org") != "REJECT" || again.current.Load().Problem == "" {
			t.Fatal("offline restart", e)
		}
	}
	name = "offline"
	updated := b.current.Load().Updated
	current = current.Add(48 * time.Hour)
	c.Auto = false
	saveSettings(t, b, c)
	if b.current.Load().Updated != updated || b.current.Load().Next != 0 {
		t.Fatal("disabling updates must work offline and keep the last actual check time")
	}
	current = current.Add(8 * 24 * time.Hour)
	name = "three.org"
	if b.Due() != nil || live.Preview("two.org") != "REJECT" {
		t.Fatal("disabled auto")
	}
	if b.Refresh() != nil || live.Preview("three.org") != "REJECT" {
		t.Fatal("manual refresh")
	}
	c.URL = ""
	saveSettings(t, b, c)
	if b.current.Load().Sources != 0 || live.Preview("existing.cn") != "DIRECT" {
		t.Fatal("unsubscribe")
	}
}
func TestStandaloneAndGeo(t *testing.T) {
	b, e := OpenRuleBook(t.TempDir(), "")
	if e != nil {
		t.Fatal(e)
	}
	b.fetch = func(ctx context.Context, s provider, cache feedCache) (feedCache, error) {
		var text string
		switch {
		case s.Behavior == "ipcidr":
			text = "12.0.0.0/8"
		case s.Behavior == "classical":
			text = "payload: ['DOMAIN,blocked.org']"
		default:
			text = "+.example.com"
		}
		return feedCache{Data: []byte(text)}, nil
	}
	opt := b.current.Load().RuleSettings
	opt.Kind = "classical"
	opt.Action = "REJECT"
	opt.URL = "https://example.org/sub"
	opt.Text = "GEOSITE,jp,DIRECT\nGEOIP,JP,DIRECT\nMATCH,Harbor"
	saveSettings(t, b, opt)
	for h, expect := range map[string]string{"blocked.org": "REJECT", "example.com": "DIRECT", "12.0.0.3": "DIRECT", "9.80.1.1": "PROXY"} {
		if got := b.Live().Preview(h); got != expect {
			t.Errorf("got %s for %s", got, h)
		}
	}
	if !strings.Contains(b.Export(), "RULE-SET,harbor-feed,REJECT") {
		t.Fatal("missing export")
	}
}
func TestHTTPFeeds(t *testing.T) {
	for _, url := range []string{"file:///etc/test", "http://example.com", "https://127.0.0.1/", "https://10.0.0.4/", "https://user:pass@site.com", "https://[::1]", "https://host.local"} {
		if checkFeedURL(url) == nil {
			t.Error("unsafe address")
		}
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == "v1" {
			w.WriteHeader(304)
			return
		}
		w.Header().Set("ETag", "v1")
		io.WriteString(w, "MATCH,Harbor")
	}))
	defer server.Close()
	client := server.Client()
	base := client.Transport.(*http.Transport).Clone()
	base.DialContext = func(ctx context.Context, netw, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, netw, server.Listener.Addr().String())
	}
	client.Transport = base
	req := provider{URL: "https://example.com/"}
	fetch := downloader(client)
	first, e := fetch(context.Background(), req, feedCache{})
	if e != nil {
		t.Fatal(e)
	}
	second, e := fetch(context.Background(), req, first)
	if e != nil || string(second.Data) != "MATCH,Harbor" {
		t.Fatal("304", e)
	}
	req.Size = 3
	if _, e = fetch(context.Background(), req, feedCache{}); e == nil {
		t.Fatal("size-limit")
	}
}
func TestConcurrentPolicy(t *testing.T) {
	b, err := OpenRuleBook(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	p := b.Live()
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Go(func() {
			for i := 0; i < 1000; i++ {
				p.Preview("foo.com")
				b.State()
			}
		})
	}
	c := b.current.Load().RuleSettings
	for i := 0; i < 16; i++ {
		c.Text = []string{"MATCH,DIRECT", "MATCH,Harbor"}[i%2]
		saveSettings(t, b, c)
	}
	wg.Wait()
}
func TestRealMihomoRules(t *testing.T) {
	bin := os.Getenv("MIHOMO")
	if bin == "" {
		t.Skip("set MIHOMO")
	}
	dir := t.TempDir()
	for _, doc := range []string{DefaultRules, inlineExample} {
		config := "proxy-groups:\n  - {name: Harbor, type: select, proxies: [DIRECT]}\n" + doc
		if e := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(config), 0600); e != nil {
			t.Fatal(e)
		}
		if out, e := exec.Command(bin, "-t", "-d", dir).CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, out)
		}
	}
	for behavior, text := range map[string]string{"domain": "+.example.org\n.only.cn\n*.unit.net\n", "ipcidr": "1.2.3.0/24\n10.0.0.1/32\n2001:db8::/32\n"} {
		from, to := filepath.Join(dir, "src"), filepath.Join(dir, "out.mrs")
		if e := os.WriteFile(from, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
		if out, e := exec.Command(bin, "convert-ruleset", behavior, "text", from, to).CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, out)
		}
		buf, _ := os.ReadFile(to)
		doc := document{Rules: []string{"RULE-SET,x,REJECT", "MATCH,Harbor"}, Providers: map[string]provider{"x": {Type: "http", Format: "mrs", Behavior: behavior}}}
		p, e := compileRules(doc, func(provider) ([]byte, error) { return buf, nil })
		if e != nil {
			t.Fatal(e)
		}
		if behavior == "domain" {
			if p.Preview("example.org") != "REJECT" || p.Preview("a.only.cn") != "REJECT" || p.Preview("only.cn") != "PROXY" || p.Preview("a.unit.net") != "REJECT" {
				t.Fatal("domain MRS")
			}
		} else if p.Preview("1.2.3.4") != "REJECT" || p.Preview("10.0.0.1") != "REJECT" || p.Preview("1.2.4.0") != "PROXY" {
			t.Fatal("IP MRS")
		}
	}
}

func TestLiveAliasesAndFeedDial(t *testing.T) {
	b, err := OpenRuleBook(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	chosen := ""
	dial := func(path string) dialFunc {
		return func(_ context.Context, network, address string) (net.Conn, error) {
			chosen = path + " " + network + " " + address
			a, peer := net.Pipe()
			peer.Close()
			return a, nil
		}
	}
	r := &router{policy: b.Live(), tunnel: dial("tunnel"), direct: dial("direct"), lookup: func(_ context.Context, host string) ([]string, error) {
		return []string{"192.168.1.1", "198.18.0.3", "8.8.8.8"}, nil
	}}
	bridge := &packetBridge{routes: r, aliases: make(map[binding]netip.Addr), reverse: make(map[netip.Addr]binding)}
	ips, e := bridge.lookup(t.Context(), "example.org")
	if e != nil || len(ips) != 1 || !aliasSpace.Contains(ips[0]) {
		t.Fatalf("expected alias, got %v %v", ips, e)
	}
	check := func(port string, want string) {
		t.Helper()
		chosen = ""
		c, err := bridge.dial(t.Context(), "tcp4", net.JoinHostPort(ips[0].String(), port))
		if c != nil {
			c.Close()
		}
		if want == "" && errors.Is(err, errBlocked) && chosen == "" {
			return
		}
		if err != nil || chosen != want+" tcp4 8.8.8.8:"+port {
			t.Fatalf("route %q %v", chosen, err)
		}
	}
	check("443", "tunnel")
	opt := b.current.Load().RuleSettings
	opt.Text = "DST-PORT,80,REJECT\nDOMAIN,example.org,DIRECT\nMATCH,REJECT"
	saveSettings(t, b, opt)
	check("443", "direct")
	check("80", "")
	b.upstream.Store(r)
	conn, err := b.feedDial(t.Context(), "tcp", "rejected.org:443")
	if err != nil || chosen != "tunnel tcp4 8.8.8.8:443" {
		t.Fatal(chosen, err)
	}
	conn.Close()
	if _, err = b.feedDial(t.Context(), "tcp", "192.168.1.1:443"); err == nil {
		t.Fatal("tunnel feed reached LAN")
	}
}
