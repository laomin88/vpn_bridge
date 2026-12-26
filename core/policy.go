package piranha

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// An empty policy is the original, all-tunnel client. Profiles never contain
// local routing preferences. Only the client settings editor can grant DIRECT.
const previousRules = `rules:
  - DOMAIN-SUFFIX,cn,DIRECT
  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - MATCH,Harbor`

type action string

const (
	viaTunnel action = "PROXY"
	direct    action = "DIRECT"
	reject    action = "REJECT"
)

type rule struct {
	kind, pattern string
	prefix        netip.Prefix
	route         action
	noResolve     bool
	flags         uint8
	re            *regexp.Regexp
	ports         [][2]uint16
	set           *ruleSet
}
type Policy struct {
	rules []rule
	flow  bool
	live  *RuleBook
}

func (p *Policy) snapshot() *Policy {
	if p != nil && p.live != nil {
		return p.live.active.Load()
	}
	return p
}
func validDomain(s string) bool {
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

type decision struct {
	host, network              string
	ip                         netip.Addr
	port                       uint16
	resolved, needIP, needFlow bool
}

func (d *decision) test(r *rule, skip bool) bool {
	skip = skip || r.noResolve
	switch r.kind {
	case "MATCH":
		return true
	case "DOMAIN":
		return d.host == r.pattern
	case "DOMAIN-SUFFIX":
		return d.host == r.pattern || strings.HasSuffix(d.host, "."+r.pattern)
	case "DOMAIN-KEYWORD":
		return strings.Contains(d.host, r.pattern)
	case "DOMAIN-REGEX", "DOMAIN-WILDCARD":
		return d.host != "" && r.re.MatchString(d.host)
	case "PATTERN":
		return matchPattern(d.host, r.pattern, r.flags)
	case "NETWORK", "DST-PORT":
		if d.port == 0 {
			d.needFlow = true
			return false
		}
		if r.kind == "NETWORK" {
			return strings.TrimSuffix(d.network, "4") == r.pattern
		}
		for _, pair := range r.ports {
			if d.port >= pair[0] && d.port <= pair[1] {
				return true
			}
		}
		return false
	case "IP-CIDR6":
		return false
	case "PRIVATE":
		if !d.resolve(skip, true) {
			return false
		}
		return d.ip.IsPrivate() || d.ip.IsLoopback() || d.ip.IsLinkLocalUnicast()
	case "IP-CIDR":
		return d.resolve(skip, privateNetwork(r.prefix)) && r.prefix.Contains(d.ip)
	case "RULE-SET", "GEOSITE", "GEOIP":
		s := r.set
		if d.host != "" && s.domain(d.host) {
			return true
		}
		if len(s.widths) > 0 && d.resolve(skip, false) && s.ip(d.ip) {
			return true
		}
		for i := range s.other {
			if d.test(&s.other[i], skip) {
				return true
			}
		}
	}
	return false
}

// The tunnel resolves hostnames before dialing. Track when Mihomo would
// have requested DNS separately so no-resolve retains its original meaning.
func (d *decision) resolve(skip, privateOnly bool) bool {
	if !d.resolved && skip {
		return false
	}
	d.resolved = true
	if !d.ip.IsValid() && !privateOnly {
		d.needIP = true
	}
	return d.ip.IsValid()
}
func (p *Policy) decide(host string, ip netip.Addr, network string, port uint16) action {
	p = p.snapshot()
	if p == nil || host == "harbor.test" || ip == gatewayIP {
		return viaTunnel
	}
	d := decision{host: host, ip: ip, network: network, port: port, resolved: host == ""}
	for i := range p.rules {
		r := &p.rules[i]
		if d.test(r, false) {
			return r.route
		}
		if d.needIP || d.needFlow {
			return ""
		}
	}
	return viaTunnel
}
func (p *Policy) match(host string, ip netip.Addr) action { return p.decide(host, ip, "", 0) }
func (p *Policy) Preview(value string) string {
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), ".")
	var ip netip.Addr
	if a, e := netip.ParseAddr(host); e == nil && a.Is4() {
		ip = a
		host = ""
	} else if !validDomain(host) {
		return "请输入域名或 IPv4 地址"
	}
	if a := p.match(host, ip); a != "" {
		return string(a)
	}
	if x := p.snapshot(); x != nil && x.flow {
		return "需连接信息判断"
	}
	return "需解析 IP 后判断"
}

type dialFunc func(context.Context, string, string) (net.Conn, error)
type routeTarget struct {
	ip    netip.Addr
	route action
}
type router struct {
	policy         *Policy
	lookup         func(context.Context, string) ([]string, error)
	tunnel, direct dialFunc
}

var errBlocked = errors.New("访问被规则或地址限制拒绝")

// Resolve via the peer even for DIRECT. Decide on the exact IPv4 address
// used to dial, so a second DNS answer cannot change the selected path.
func (r *router) targets(ctx context.Context, host string) ([]routeTarget, error) {
	return r.flowTargets(ctx, host, "", 0)
}
func (r *router) flowTargets(ctx context.Context, host, network string, port uint16) ([]routeTarget, error) {
	policy := r.policy.snapshot()
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if ip, err := netip.ParseAddr(host); err == nil && ip.Is4() {
		return []routeTarget{{ip, policy.decide("", ip, network, port)}}, nil
	}
	if !validDomain(host) || policy.decide(host, netip.Addr{}, network, port) == reject {
		return nil, errBlocked
	}
	addresses, err := r.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	var out []routeTarget
	for _, address := range addresses {
		ip, err := netip.ParseAddr(address)
		if err != nil || !(public(ip) || (host == "harbor.test" && ip == gatewayIP)) {
			continue
		}
		route := policy.decide(host, ip, network, port)
		if route != reject {
			out = append(out, routeTarget{ip, route})
		}
	}
	if len(out) == 0 {
		return nil, errBlocked
	}
	return out, nil
}

func (r *router) connect(ctx context.Context, network string, dst routeTarget, port uint16) (net.Conn, error) {
	address := netip.AddrPortFrom(dst.ip, port).String()
	switch dst.route {
	case direct:
		if !public(dst.ip) && !dst.ip.IsPrivate() || dst.ip == gatewayIP {
			return nil, errBlocked
		}
		return r.direct(ctx, network, address)
	case viaTunnel:
		return r.tunnel(ctx, network, address)
	default:
		return nil, errBlocked
	}
}

func (r *router) dialHTTP(ctx context.Context, _ string, address string) (net.Conn, error) {
	ctx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return nil, errBlocked
	}
	targets, err := r.flowTargets(ctx, host, "tcp4", uint16(n))
	if err != nil {
		return nil, err
	}
	for _, dst := range targets {
		// A failed proxy connection must never retry over a different route.
		if dst.route != targets[0].route {
			continue
		}
		var c net.Conn
		c, err = r.connect(ctx, "tcp4", dst, uint16(n))
		if err == nil {
			return c, nil
		}
	}
	return nil, err
}
