package piranha

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOfflineDefaults(t *testing.T) {
	dir := t.TempDir()
	b, e := OpenRuleBook(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	opt := b.current.Load()
	if !opt.Builtin || opt.Count != 5 || opt.Sources != 3 || !opt.Auto || opt.Updated != 0 || opt.Next < time.Now().Unix()+day-3 {
		t.Fatalf("unexpected seed state %s", b.State())
	}
	if st, e := os.Stat(b.cacheFile()); e != nil || st.Size() > 4096 {
		t.Fatal("packaged lists were duplicated on disk", e)
	}
	b.fetch = func(context.Context, provider, feedCache) (feedCache, error) {
		t.Fatal("local edit or early check unexpectedly accessed the internet")
		return feedCache{}, nil
	}
	if err := b.Due(); err != nil {
		t.Fatal(err)
	}
	conf := opt.RuleSettings
	conf.Interval = 3600
	saveSettings(t, b, conf)
	checkTime := opt.Next - day + 3600
	b, e = OpenRuleBook(dir, "")
	if e != nil || b.current.Load().Next != checkTime {
		t.Fatal("first scheduled check moved after restart", e)
	}
	for host, want := range map[string]string{"1rx.io": "REJECT", "sub.1rx.io": "REJECT", "www.qq.com": "DIRECT", "www.baidu.com": "DIRECT", "example.cn": "DIRECT", "192.168.10.4": "DIRECT", "1.1.8.2": "DIRECT", "8.8.8.8": "PROXY", "harbor.test": "PROXY"} {
		if got := b.Live().Preview(host); got != want {
			t.Errorf("%s got %s", host, got)
		}
	}
	if b.Live().decide("www.google.com", netip.MustParseAddr("8.8.8.8"), "tcp4", 443) != viaTunnel {
		t.Fatal("unexpected overseas path")
	}
	if _, e := ParseRules(b.Export()); e != nil {
		t.Fatal("default export cannot load offline", e)
	}
	if _, e := ParseRules(strings.Replace(DefaultRules, "GEOSITE,cn", "GEOSITE,other", 1)); e == nil {
		t.Fatal("unexpected fallback for unrelated source")
	}
}

func TestPackagedRefresh(t *testing.T) {
	dir := t.TempDir()
	b, e := OpenRuleBook(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	now := time.Unix(b.current.Load().Next, 0)
	b.now = func() time.Time { return now }
	live := b.Live()
	calls := 0
	fail := true
	b.fetch = func(_ context.Context, p provider, old feedCache) (feedCache, error) {
		calls++
		if old.Seeded == 0 || len(old.Data) == 0 {
			t.Fatal("seed not retained")
		}
		if p.URL == geoBase+"geoip/cn.list" && fail {
			return feedCache{}, errors.New("offline")
		}
		data := map[string]string{"geosite/category-ads-all.list": "+.blocked.example", "geosite/cn.list": "+.local.example", "geoip/cn.list": "8.0.0.0/8"}[strings.TrimPrefix(p.URL, geoBase)]
		return feedCache{Data: []byte(data)}, nil
	}
	if b.Due() == nil || calls != 3 || live.Preview("1rx.io") != "REJECT" || b.current.Load().Updated != 0 || b.current.Load().Next != now.Unix()+900 {
		t.Fatal("incomplete batch replaced offline rules")
	}
	if b.Due() != nil || calls != 3 {
		t.Fatal("missed retry interval")
	}
	fail = false
	now = now.Add(15 * time.Minute)
	if e = b.Due(); e != nil || calls != 6 || live.Preview("blocked.example") != "REJECT" || live.Preview("8.8.8.8") != "DIRECT" || live.Preview("local.example") != "DIRECT" {
		t.Fatal("automatic replacement failed", e)
	}
	if b.current.Load().Next != now.Unix()+day || b.current.Load().Updated != now.Unix() || b.current.Load().Problem != "" {
		t.Fatal("wrong refresh state")
	}
	other, e := OpenRuleBook(dir, "")
	if e != nil || other.Live().Preview("blocked.example") != "REJECT" {
		t.Fatal("lost remote copy on restart", e)
	}
	other.fetch = func(context.Context, provider, feedCache) (feedCache, error) {
		return feedCache{Data: []byte("not a valid list")}, nil
	}
	if other.Refresh() == nil || other.Live().Preview("blocked.example") != "REJECT" {
		t.Fatal("invalid refresh replaced last known good")
	}
}

func TestUpgradeBundledRules(t *testing.T) {
	for _, cfg := range []struct {
		text    string
		builtin bool
	}{
		{previousRules, true},
		{strings.ReplaceAll(previousRules, ",no-resolve", ""), true},
		{"rules:\n  - DOMAIN,work.example,DIRECT\n  - MATCH,Harbor", false},
		{strings.Replace(previousRules, "192.168.", "192.169.", 1), false},
	} {
		dir := t.TempDir()
		old := diskState{State: ruleState{RuleSettings: RuleSettings{Text: cfg.text, Kind: "rules", Action: "Harbor", Interval: 21600, Auto: false}}}
		data, _ := json.Marshal(old)
		if e := os.WriteFile(filepath.Join(dir, "routes.json"), data, 0600); e != nil {
			t.Fatal(e)
		}
		b, e := OpenRuleBook(dir, "")
		if e != nil {
			t.Fatal(e)
		}
		state := b.current.Load()
		if state.Builtin != cfg.builtin || state.Auto || state.Interval != 21600 || state.Next != 0 || (!cfg.builtin && b.Export() != cfg.text) {
			t.Errorf("unexpected migration: %s", b.State())
		}
		// A later explicit choice to use the old template must stick.
		opt := state.RuleSettings
		opt.Text = previousRules
		saveSettings(t, b, opt)
		b, e = OpenRuleBook(dir, "")
		if e != nil || b.current.Load().Builtin {
			t.Fatal("upgraded an explicit custom selection", e)
		}
	}
}
