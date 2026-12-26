package piranha

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/sys/unix"
)

// A single root subscription can contain many independently refreshed
// rule-providers. Standalone lists are inserted before the user's fallback.
type RuleSettings struct {
	Text     string `json:"text"`
	URL      string `json:"url"`
	Kind     string `json:"kind"`
	Action   string `json:"action"`
	Interval int    `json:"interval"`
	Auto     bool   `json:"auto"`
}
type ruleState struct {
	RuleSettings
	Feeds   map[string]feedCache `json:"-"`
	Updated int64                `json:"updated"`
	Next    int64                `json:"next"`
	Problem string               `json:"problem"`
	Count   int                  `json:"count"`
	Sources int                  `json:"sources"`
	Builtin bool                 `json:"builtin"`
}
type diskState struct {
	State  ruleState
	Cache  map[string]feedCache
	Schema int
}
type RuleBook struct {
	dir        string
	now        func() time.Time
	fetch      fetchFunc
	write      sync.Mutex
	current    atomic.Pointer[ruleState]
	active     atomic.Pointer[Policy]
	upstream   atomic.Pointer[router]
	start      sync.Once
	stamp      os.FileInfo
	legacyFile bool
}

func OpenRuleBook(dir, legacy string) (*RuleBook, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("缺少规则存储目录")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, errors.New("无法创建规则目录")
	}
	b := &RuleBook{dir: dir, now: time.Now}
	b.fetch = downloader(feedHTTP(b.feedDial))
	if err := b.reload(); err != nil {
		return nil, err
	}
	if !b.needsSetup() {
		return b, nil
	}
	// Serialize first-run setup with the iOS extension and recheck the file.
	file, e := b.lockFile()
	if e != nil {
		return nil, e
	}
	defer file.Close()
	if err := b.reload(); err != nil {
		return nil, err
	}
	if !b.needsSetup() {
		return b, nil
	}
	opt := RuleSettings{Text: legacy, Kind: "rules", Action: "Harbor", Interval: day, Auto: true}
	if prev := b.current.Load(); prev != nil {
		opt = prev.RuleSettings
	}
	if opt.Text == "" || oldTemplate(opt.Text) {
		opt.Text = DefaultRules
	}
	state, compiled, err := b.compile(context.Background(), opt, nil, cachedOnly)
	if err != nil {
		return nil, err
	}
	if err := b.commit(state); err != nil {
		return nil, err
	}
	b.publish(state, compiled)
	return b, nil
}
func (b *RuleBook) needsSetup() bool {
	s := b.current.Load()
	return s == nil || b.legacyFile && s.URL == "" && s.Sources == 0 && oldTemplate(s.Text)
}
func (b *RuleBook) Live() *Policy                   { return &Policy{live: b} }
func (b *RuleBook) publish(s *ruleState, p *Policy) { b.active.Store(p); b.current.Store(s) }
func (b *RuleBook) State() string                   { v, _ := json.Marshal(b.current.Load()); return string(v) }
func (b *RuleBook) cacheFile() string               { return filepath.Join(b.dir, "routes.json") }
func (b *RuleBook) reload() error {
	file := b.cacheFile()
	stat, e := os.Stat(file)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil || stat.Size() > 40<<20 {
		return errors.New("无法读取订阅缓存")
	}
	if b.stamp != nil && os.SameFile(stat, b.stamp) {
		return nil
	}
	raw, e := os.ReadFile(file)
	var saved diskState
	if e != nil || json.Unmarshal(raw, &saved) != nil {
		return errors.New("订阅缓存损坏")
	}
	old := &saved.State
	old.Feeds = saved.Cache
	s, p, e := b.compile(context.Background(), old.RuleSettings, old, cachedOnly)
	if e != nil {
		return errors.New("未能校验本机规则缓存")
	}
	s.Updated, s.Problem = old.Updated, old.Problem
	if old.Problem != "" && old.Next != 0 && old.Next < b.now().Add(16*time.Minute).Unix() {
		s.Next = old.Next
	}
	b.publish(s, p)
	b.stamp = stat
	b.legacyFile = saved.Schema == 0
	return nil
}
func (b *RuleBook) commit(s *ruleState) error {
	// The immutable snapshots already live in the application binary.
	cache := make(map[string]feedCache, len(s.Feeds))
	for k, entry := range s.Feeds {
		if entry.Seeded != 0 {
			entry.Data = nil
		}
		cache[k] = entry
	}
	data, err := json.Marshal(diskState{State: *s, Cache: cache, Schema: 1})
	if err != nil || len(data) > 40<<20 {
		return errors.New("规则缓存超过容量限制")
	}
	f, e := os.CreateTemp(b.dir, ".rules-*")
	if e != nil {
		return errors.New("无法建立规则缓存")
	}
	defer os.Remove(f.Name())
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil || os.Rename(f.Name(), b.cacheFile()) != nil {
		return errors.New("无法写入规则缓存")
	}
	b.stamp, _ = os.Stat(b.cacheFile())
	b.legacyFile = false
	return nil
}
func yamlText(doc document) string {
	for i, raw := range doc.Rules {
		line, _, _ := strings.Cut(raw, "#")
		f := strings.Split(line, ",")
		for j := range f {
			f[j] = strings.TrimSpace(f[j])
		}
		pos := 2
		if strings.EqualFold(f[0], "MATCH") {
			pos = 1
		}
		if len(f) > pos {
			switch strings.ToUpper(f[pos]) {
			case "PROXY", "HARBOR", "HARBOR-WIREGUARD":
				f[pos] = "Harbor"
			case "DIRECT", "REJECT", "REJECT-DROP":
				f[pos] = strings.ToUpper(f[pos])
			}
			if len(f) == pos+2 && strings.EqualFold(f[pos+1], "no-resolve") {
				f[pos+1] = "no-resolve"
			}
		}
		f[0] = strings.ToUpper(f[0])
		doc.Rules[i] = strings.Join(f, ",")
	}
	var data bytes.Buffer
	enc := yaml.NewEncoder(&data)
	enc.SetIndent(2)
	_ = enc.Encode(doc)
	_ = enc.Close()
	return strings.TrimSpace(data.String())
}
func canonical(doc document) string {
	clean := make([]string, 0, len(doc.Rules))
	for _, l := range doc.Rules {
		if first, _, _ := strings.Cut(l, "#"); strings.TrimSpace(first) != "" {
			clean = append(clean, l)
		}
	}
	doc.Rules = clean
	return yamlText(doc)
}

type loadMode int

const (
	cachedOnly loadMode = iota
	fetchMissing
	fetchExpired
	fetchAll
)

func (b *RuleBook) compile(ctx context.Context, c RuleSettings, old *ruleState, mode loadMode) (*ruleState, *Policy, error) {
	now := b.now().Unix()
	c.URL = strings.TrimSpace(c.URL)
	if c.Interval < 60 || c.Interval > 31536000 {
		return nil, nil, errors.New("更新间隔应为 60 秒到 365 天")
	}
	if c.Kind == "" {
		c.Kind = "rules"
	}
	if c.Action == "" {
		c.Action = "Harbor"
	}
	s := &ruleState{RuleSettings: c, Feeds: map[string]feedCache{}}
	total := 0
	load := func(spec provider) ([]byte, error) {
		key := spec.Behavior + ":" + spec.Format + ":" + spec.URL
		interval := spec.Interval
		if interval == 0 {
			interval = c.Interval
		}
		interval = max(60, interval)
		entry, exists := s.Feeds[key]
		if !exists {
			if old != nil {
				entry = old.Feeds[key]
			}
			if len(entry.Data) == 0 && entry.Checked == 0 {
				if seed := packagedData(spec); seed != nil {
					entry.Data = seed
					if entry.Seeded == 0 {
						entry.Seeded = now
					}
				}
			}
			last := max(entry.Checked, entry.Seeded)
			expired := last+int64(interval) <= now || last > now
			if mode != cachedOnly && (mode == fetchAll || len(entry.Data) == 0 || mode == fetchExpired && expired) {
				fresh, e := b.fetch(ctx, spec, entry)
				if e != nil {
					return nil, e
				}
				entry = fresh
				entry.Seeded = 0
				entry.Checked = now
			}
			if len(entry.Data) == 0 {
				return nil, errNeedsUpdate
			}
			if spec.Behavior == "rules" {
				// Strip credentials and unrelated application settings before caching.
				doc, e := source(string(entry.Data))
				if e != nil {
					return nil, e
				}
				entry.Data = []byte(canonical(doc))
			}
			total += len(entry.Data)
			if total > maxTotal || len(s.Feeds) >= 65 {
				return nil, errors.New("订阅合计超过 16 MB 或来源过多")
			}
			s.Feeds[key] = entry
			s.Updated = max(s.Updated, entry.Checked)
		}
		if spec.Size > 0 && len(entry.Data) > spec.Size {
			return nil, errors.New("规则集超过 size-limit")
		}
		due := max(entry.Checked, entry.Seeded) + int64(interval)
		if max(entry.Checked, entry.Seeded) > now {
			due = now
		}
		if s.Next == 0 || due < s.Next {
			s.Next = due
		}
		return entry.Data, nil
	}
	text := c.Text
	if c.URL != "" {
		if err := checkFeedURL(c.URL); err != nil {
			return nil, nil, err
		}
		if c.Kind == "rules" {
			body, e := load(provider{Type: "http", Behavior: "rules", URL: c.URL, Size: maxSource})
			if e != nil {
				return nil, nil, e
			}
			text = string(body)
		}
	}
	doc, e := source(text)
	if e != nil {
		return nil, nil, e
	}
	if c.URL != "" && c.Kind != "rules" {
		if _, err := policyAction(c.Action); err != nil {
			return nil, nil, err
		}
		kind := c.Kind
		if kind != "domain" && kind != "ipcidr" && kind != "classical" {
			return nil, nil, errors.New("未知订阅类型")
		}
		spec := provider{Type: "http", Behavior: kind, URL: c.URL, Format: "auto"}
		data, e := load(spec)
		if e != nil {
			return nil, nil, e
		}
		switch {
		case bytes.HasPrefix(data, []byte{0x28, 0xb5, 0x2f, 0xfd}):
			spec.Format = "mrs"
		case isYAMLList(data):
			spec.Format = "yaml"
		default:
			spec.Format = "text"
		}
		if e = spec.validate(); e != nil {
			return nil, nil, e
		}
		if doc.Providers == nil {
			doc.Providers = map[string]provider{}
		}
		if _, ok := doc.Providers["harbor-feed"]; ok {
			return nil, nil, errors.New("harbor-feed 名称已被占用")
		}
		doc.Providers["harbor-feed"] = spec
		doc.Rules = append([]string{"RULE-SET,harbor-feed," + c.Action}, doc.Rules...)
	}
	p, e := compileRules(doc, func(spec provider) ([]byte, error) {
		if spec.URL == c.URL && spec.Behavior == c.Kind && c.Kind != "rules" {
			spec.Format = "auto"
		}
		return load(spec)
	})
	if e != nil {
		return nil, nil, e
	}
	// Keep a local draft separate from a remote root document.
	if c.URL == "" || c.Kind != "rules" {
		if c.URL != "" {
			delete(doc.Providers, "harbor-feed")
			doc.Rules = doc.Rules[1:]
		}
		s.Text = canonical(doc)
	} else if old != nil {
		s.Text = old.Text
	} else {
		s.Text = DefaultRules
	}
	if len(s.Text) > maxSource {
		return nil, nil, errors.New("转换后规则过大")
	}
	s.Count, s.Sources = len(p.rules), len(s.Feeds)
	s.Builtin = c.URL == "" && s.Text == DefaultRules
	if !s.Auto {
		s.Next = 0
	}
	return s, p, nil
}
func isYAMLList(data []byte) bool {
	for line := range strings.Lines(string(data)) {
		s := strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		return strings.HasPrefix(s, "payload:") || strings.HasPrefix(s, "---") || strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "[") || strings.HasPrefix(s, "{")
	}
	return false
}
func (b *RuleBook) Save(raw string) error {
	var config RuleSettings
	if json.Unmarshal([]byte(raw), &config) != nil {
		return errors.New("无法读取规则设置")
	}
	return b.update(&config, false)
}
func (b *RuleBook) Refresh() error { return b.update(nil, true) }
func (b *RuleBook) lockFile() (*os.File, error) {
	file, e := os.OpenFile(filepath.Join(b.dir, "update.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, errors.New("规则目录不可用")
	}
	if unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		file.Close()
		return nil, errors.New("另一进程正在更新规则")
	}
	return file, nil
}
func (b *RuleBook) update(config *RuleSettings, manual bool) error {
	if config == nil && !manual {
		// Keep the Android JobService alive if a startup check is still fetching.
		b.write.Lock()
	} else if !b.write.TryLock() {
		return errors.New("正在更新，请稍后重试")
	}
	defer b.write.Unlock()
	// The iOS app and its tunnel extension share this private directory.
	file, e := b.lockFile()
	if e != nil {
		return e
	}
	defer file.Close()
	if e = b.reload(); e != nil {
		return e
	}
	old := b.current.Load()
	c := old.RuleSettings
	if config != nil {
		c = *config
	} else if !manual && (!c.Auto || old.Next == 0 || old.Next > b.now().Unix()) {
		return nil
	}
	ctx, stop := context.WithTimeout(context.Background(), 90*time.Second)
	defer stop()
	// Saving local edits must work offline when all lists are already present.
	// Only a scheduled/manual refresh or a new provider requires a download.
	mode := fetchExpired
	if config != nil {
		mode = fetchMissing
	} else if manual {
		mode = fetchAll
	}
	s, p, e := b.compile(ctx, c, old, mode)
	if e != nil {
		if config == nil {
			previous := *old
			previous.Problem = e.Error()
			if previous.Auto {
				previous.Next = b.now().Add(15 * time.Minute).Unix()
			}
			if b.commit(&previous) == nil {
				b.current.Store(&previous)
			}
		}
		return e
	}
	if e = b.commit(s); e != nil {
		return e
	}
	b.publish(s, p)
	return nil
}
func (b *RuleBook) Start() {
	b.start.Do(func() {
		// OpenRuleBook already read the shared file. Don't take the writer lock
		// on startup unless a feed is actually due; editing is available at once.
		state := b.current.Load()
		due := state.Auto && state.Next != 0 && state.Next <= b.now().Unix()
		go func() {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			if due {
				_ = b.Due()
			}
			// The iOS extension must still see writes from the other process
			// when scheduled downloads are disabled.
			for range ticker.C {
				_ = b.update(nil, false)
			}
		}()
	})
}
func (b *RuleBook) Preview(raw, value string) string {
	var opt RuleSettings
	if json.Unmarshal([]byte(raw), &opt) != nil {
		return "无法读取设置"
	}
	if opt == b.current.Load().RuleSettings && value != "" {
		return b.Live().Preview(value)
	}
	_, p, e := b.compile(context.Background(), opt, b.current.Load(), cachedOnly)
	if e != nil {
		return e.Error()
	}
	if value == "" {
		return ""
	}
	return p.Preview(value)
}
func (b *RuleBook) Export() string {
	s := b.current.Load()
	if s.URL != "" && s.Kind == "rules" {
		return string(s.Feeds["rules::"+s.URL].Data)
	}
	if s.URL != "" {
		doc, e := source(s.Text)
		if e != nil {
			return ""
		}
		if doc.Providers == nil {
			doc.Providers = map[string]provider{}
		}
		data := s.Feeds[s.Kind+":auto:"+s.URL].Data
		format := "text"
		if isYAMLList(data) {
			format = "yaml"
		} else if bytes.HasPrefix(data, []byte{0x28, 0xb5, 0x2f, 0xfd}) {
			format = "mrs"
		}
		doc.Providers["harbor-feed"] = provider{Type: "http", Behavior: s.Kind, Format: format, Interval: s.Interval, URL: s.URL}
		doc.Rules = append([]string{"RULE-SET,harbor-feed," + s.Action}, doc.Rules...)
		return canonical(doc)
	}
	return s.Text
}
func (b *RuleBook) Due() error { return b.update(nil, false) }
