package piranha

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const maxSource = 512 << 10
const maxItems = 350000

// Parse only the routing section. Never pass downloaded node definitions,
// DNS, scripts, listeners, filesystem paths or headers to the VPN engine.
type document struct {
	Rules     []string            `yaml:"rules"`
	Providers map[string]provider `yaml:"rule-providers,omitempty"`
}
type provider struct {
	Type     string   `yaml:"type"`
	Behavior string   `yaml:"behavior"`
	Format   string   `yaml:"format,omitempty"`
	URL      string   `yaml:"url,omitempty"`
	Interval int      `yaml:"interval,omitempty"`
	Payload  []string `yaml:"payload,omitempty"`
	Size     int      `yaml:"size-limit,omitempty"`
}

func yamlRoot(text string) (*yaml.Node, error) {
	d := yaml.NewDecoder(strings.NewReader(text))
	var n, y yaml.Node
	if d.Decode(&n) != nil || len(n.Content) != 1 || d.Decode(&y) != io.EOF {
		return nil, errors.New("YAML 格式错误，请使用单个规则文档")
	}
	return n.Content[0], nil
}
func mapping(n *yaml.Node) (map[string]*yaml.Node, error) {
	if n.Kind != yaml.MappingNode {
		return nil, errors.New("需要 YAML 映射")
	}
	v := map[string]*yaml.Node{}
	for i := 0; i < len(n.Content); i += 2 {
		k := n.Content[i]
		if k.Kind != yaml.ScalarNode || k.Value == "" || v[k.Value] != nil {
			return nil, fmt.Errorf("第 %d 行字段重名或无效", k.Line)
		}
		v[k.Value] = n.Content[i+1]
	}
	return v, nil
}
func entries(n *yaml.Node) ([]string, error) {
	if n == nil || n.Kind != yaml.SequenceNode || len(n.Content) == 0 || len(n.Content) > maxItems {
		return nil, errors.New("需要非空的规则列表")
	}
	out := make([]string, 0, len(n.Content))
	for _, item := range n.Content {
		if item.Kind != yaml.ScalarNode || item.Tag != "!!str" || strings.ContainsAny(item.Value, "\n\r\x00") {
			return nil, fmt.Errorf("第 %d 行规则应为单行文本", item.Line)
		}
		out = append(out, strings.TrimSpace(item.Value))
	}
	return out, nil
}
func cleanLines(s string) []string {
	lines := make([]string, 0, 1+strings.Count(s, "\n"))
	for line := range strings.Lines(s) {
		l, _, _ := strings.Cut(line, "#")
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "//") {
			lines = append(lines, l)
		}
	}
	return lines
}
func source(text string) (document, error) {
	var doc document
	if len(text) > maxSource || !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0 {
		return doc, errors.New("规则编码无效或超过 512 KB")
	}
	text = strings.TrimPrefix(text, "\ufeff")
	lines := cleanLines(text)
	if len(lines) == 0 {
		return doc, errors.New("请至少添加一条规则")
	}
	first := lines[0]
	if !strings.HasPrefix(first, "-") && !strings.HasPrefix(first, "[") && !strings.HasPrefix(first, "{") && !strings.Contains(strings.SplitN(first, ",", 2)[0], ":") {
		// Preserve original line numbers in legacy editor diagnostics.
		if len(lines) > 512 {
			return doc, errors.New("旧版逐行格式上限 512 条，较大列表请使用 YAML 或规则集")
		}
		doc.Rules = strings.Split(text, "\n")
		return doc, nil
	}
	n, e := yamlRoot(text)
	if e != nil {
		return doc, e
	}
	if n.Kind == yaml.SequenceNode {
		doc.Rules, e = entries(n)
		if len(doc.Rules) > 20000 {
			return doc, errors.New("主规则超过 20000 条，请使用规则集")
		}
		return doc, e
	}
	fields, e := mapping(n)
	if e != nil {
		return doc, e
	}
	doc.Rules, e = entries(fields["rules"])
	if e != nil {
		return doc, errors.New("请提供 YAML rules 列表，单独的 payload 请在订阅中选择规则集类型")
	}
	if len(doc.Rules) > 20000 {
		return doc, errors.New("主规则超过 20000 条，请使用规则集")
	}
	// Explicitly named upstreams in full Mihomo files collapse onto the one
	// Harbor tunnel. Missing group names are errors, never implicit DIRECT.
	names := map[string]bool{}
	for _, section := range []string{"proxy-groups", "proxies"} {
		if list := fields[section]; list != nil {
			for _, entry := range list.Content {
				m, _ := mapping(entry)
				if name := m["name"]; name != nil && name.Kind == yaml.ScalarNode {
					names[name.Value] = true
				}
			}
		}
	}
	for i, line := range doc.Rules {
		f := strings.Split(line, ",")
		pos := 2
		if strings.EqualFold(strings.TrimSpace(f[0]), "MATCH") {
			pos = 1
		}
		if len(f) > pos && names[strings.TrimSpace(f[pos])] {
			f[pos] = "Harbor"
			doc.Rules[i] = strings.Join(f, ",")
		}
	}
	if fields["sub-rules"] != nil {
		return doc, errors.New("暂不支持 sub-rules 子规则")
	}
	if node := fields["rule-providers"]; node != nil {
		ps, err := mapping(node)
		if err != nil || len(ps) > 64 {
			return doc, errors.New("rule-providers 格式错误或超过 64 项")
		}
		doc.Providers = make(map[string]provider)
		for name, item := range ps {
			spec, err := mapping(item)
			if err != nil {
				return doc, err
			}
			var p provider
			for key, v := range spec {
				if v.Kind != yaml.ScalarNode && key != "payload" {
					return doc, fmt.Errorf("第 %d 行含不支持的规则集选项", v.Line)
				}
				switch key {
				case "type":
					p.Type = v.Value
				case "behavior":
					p.Behavior = v.Value
				case "format":
					p.Format = v.Value
				case "path": // Disk paths are never used.
				case "url":
					p.URL = v.Value
				case "interval":
					p.Interval, err = strconv.Atoi(v.Value)
				case "size-limit":
					p.Size, err = strconv.Atoi(v.Value)
				case "payload":
					p.Payload, err = entries(v)
				case "proxy":
					if v.Value != "DIRECT" {
						return doc, errors.New("规则集不支持指定下载代理")
					}
				default:
					return doc, fmt.Errorf("第 %d 行含不支持的规则集选项", v.Line)
				}
				if err != nil {
					return doc, fmt.Errorf("第 %d 行规则集参数无效", v.Line)
				}
			}
			if err = p.validate(); err != nil {
				return doc, fmt.Errorf("第 %d 行规则集错误，%w", item.Line, err)
			}
			doc.Providers[name] = p
		}
	}
	return doc, nil
}
func (p provider) validate() error {
	if p.Behavior != "domain" && p.Behavior != "ipcidr" && p.Behavior != "classical" {
		return errors.New("behavior 须为 domain、ipcidr 或 classical")
	}
	if p.Format != "" && p.Format != "yaml" && p.Format != "text" && !(p.Format == "mrs" && p.Behavior != "classical") {
		return errors.New("不支持该规则集格式")
	}
	if p.Type == "inline" && len(p.Payload) > 0 && p.URL == "" {
		return nil
	}
	if p.Type != "http" || len(p.Payload) > 0 {
		return errors.New("支持 http 订阅和 inline 内联规则集")
	}
	if p.Interval < 0 || p.Interval > 31536000 || p.Size < 0 {
		return errors.New("更新间隔或容量无效")
	}
	return checkFeedURL(p.URL)
}
func (p provider) items(data []byte) ([]string, error) {
	if p.Type == "inline" {
		return p.Payload, nil
	}
	if p.Format == "mrs" {
		return readMRS(data, p.Behavior)
	}
	if bytes.Count(data, []byte{'\n'}) > maxItems+1024 {
		return nil, errors.New("规则集行数过多")
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, errors.New("规则集编码无效")
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	if p.Format == "text" {
		return cleanLines(text), nil
	}
	n, err := yamlRoot(text)
	if err != nil {
		return nil, err
	}
	if n.Kind == yaml.MappingNode {
		v, err := mapping(n)
		if err != nil {
			return nil, err
		}
		n = v["payload"]
	}
	return entries(n)
}

type compiler struct {
	doc            document
	load           func(provider) ([]byte, error)
	sets           map[string]*ruleSet
	items, regexes int
	flow           bool
}

func ParseRules(text string) (*Policy, error) {
	doc, e := source(text)
	if e != nil {
		return nil, e
	}
	return compileRules(doc, offlineProvider)
}
func compileRules(doc document, load func(provider) ([]byte, error)) (*Policy, error) {
	c := compiler{doc: doc, load: load, sets: map[string]*ruleSet{}}
	p := &Policy{}
	for n, raw := range doc.Rules {
		line, _, _ := strings.Cut(raw, "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(p.rules) > 0 && p.rules[len(p.rules)-1].kind == "MATCH" {
			return nil, fmt.Errorf("第 %d 行应放在 MATCH 之前", n+1)
		}
		r, err := c.parse(line, false)
		if err != nil {
			return nil, fmt.Errorf("第 %d 行，%w", n+1, err)
		}
		p.rules = append(p.rules, r)
	}
	if len(p.rules) == 0 {
		return nil, errors.New("请至少添加一条规则")
	}
	p.flow = c.flow
	return p, nil
}
func policyAction(s string) (action, error) {
	switch strings.ToUpper(s) {
	case "HARBOR", "HARBOR-WIREGUARD", "PROXY":
		return viaTunnel, nil
	case "DIRECT":
		return direct, nil
	case "REJECT", "REJECT-DROP":
		return reject, nil
	}
	return "", errors.New("未知策略，请使用 Harbor、DIRECT、REJECT 或在 YAML 中声明代理组")
}

var errSyntax = errors.New("规则参数无效")
var geoName = regexp.MustCompile(`^[a-z0-9][a-z0-9_@.\-]{0,94}$`)

func (c *compiler) parse(text string, member bool) (rule, error) {
	var r rule
	if len(text) > 4096 {
		return r, errors.New("单条规则过长")
	}
	f := strings.Split(text, ",")
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	r.kind = strings.ToUpper(f[0])
	f = f[1:]
	if r.kind != "MATCH" {
		if len(f) == 0 || f[0] == "" {
			return r, errSyntax
		}
		r.pattern = f[0]
		f = f[1:]
	} else if member {
		return r, errSyntax
	}
	if !member {
		if len(f) == 0 {
			return r, errSyntax
		}
		a, err := policyAction(f[0])
		if err != nil {
			return r, err
		}
		r.route = a
		f = f[1:]
	}
	if len(f) > 0 {
		if len(f) != 1 || !strings.EqualFold(f[0], "no-resolve") {
			return r, errSyntax
		}
		switch r.kind {
		case "IP-CIDR", "IP-CIDR6", "GEOIP", "RULE-SET":
			r.noResolve = true
		default:
			return r, errSyntax
		}
	}
	switch r.kind {
	case "MATCH":
	case "DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD":
		r.pattern = strings.TrimSuffix(strings.ToLower(r.pattern), ".")
		if !validDomain(r.pattern) && !(r.kind == "DOMAIN-KEYWORD" && r.pattern != "" && validDomain("x"+r.pattern+"x")) {
			return r, errors.New("域名或关键词无效")
		}
		if _, err := netip.ParseAddr(r.pattern); err == nil {
			return r, errors.New("请用 IP-CIDR 匹配地址")
		}
	case "DOMAIN-REGEX", "DOMAIN-WILDCARD":
		expr := r.pattern
		if r.kind == "DOMAIN-WILDCARD" {
			expr = "^" + strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(regexp.QuoteMeta(strings.ToLower(expr))) + "$"
		}
		c.regexes++
		if c.regexes > 256 || len(expr) > 512 {
			return r, errors.New("正则或通配符过多或过长")
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			return r, errors.New("正则格式无效")
		}
		r.re = re
	case "DST-PORT":
		c.flow = true
		for _, item := range strings.Split(r.pattern, "/") {
			lo, hi, ok := strings.Cut(item, "-")
			if !ok {
				hi = lo
			}
			a, e := strconv.ParseUint(lo, 10, 16)
			b, x := strconv.ParseUint(hi, 10, 16)
			if e != nil || x != nil || a > b || a == 0 {
				return r, errSyntax
			}
			r.ports = append(r.ports, [2]uint16{uint16(a), uint16(b)})
		}
	case "NETWORK":
		c.flow = true
		r.pattern = strings.ToLower(r.pattern)
		if r.pattern != "tcp" && r.pattern != "udp" {
			return r, errSyntax
		}
	case "IP-CIDR", "IP-CIDR6":
		pre, e := netip.ParsePrefix(r.pattern)
		if e != nil || pre != pre.Masked() || pre.Addr().Is4() != (r.kind == "IP-CIDR") {
			return r, errors.New("请输入规范的 IP 网段")
		}
		r.prefix = pre
	case "GEOSITE", "GEOIP", "RULE-SET":
		var spec provider
		name := r.pattern
		if r.kind == "RULE-SET" {
			if member {
				return r, errors.New("不支持嵌套 RULE-SET")
			}
			var ok bool
			spec, ok = c.doc.Providers[name]
			if !ok {
				return r, errors.New("找不到 RULE-SET 对应的 rule-providers")
			}
		} else {
			name = strings.ToLower(name)
			if !geoName.MatchString(name) {
				return r, errors.New("无效的地理规则名称")
			}
			if name == "private" && r.kind == "GEOIP" {
				r.kind = "PRIVATE"
				break
			}
			behavior := "domain"
			if r.kind == "GEOIP" {
				behavior = "ipcidr"
			}
			spec = provider{Type: "http", Behavior: behavior, Format: "text", URL: geoBase + strings.ToLower(r.kind) + "/" + name + ".list"}
		}
		key := r.kind + "," + name
		if set := c.sets[key]; set != nil {
			r.set = set
			break
		}
		if len(c.sets) >= 64 {
			return r, errors.New("最多引用 64 个规则集")
		}
		var body []byte
		var err error
		if spec.Type != "inline" {
			if c.load == nil {
				return r, errNeedsUpdate
			}
			if body, err = c.load(spec); err != nil {
				return r, err
			}
		}
		if r.set, err = c.makeSet(spec, body); err != nil {
			return r, err
		}
		c.sets[key] = r.set
	default:
		if r.kind == "PROCESS-NAME" || r.kind == "PROCESS-PATH" {
			return r, errors.New("当前客户端无法识别进程，请改用域名规则")
		}
		return r, errors.New("不支持的规则类型")
	}
	return r, nil
}
