package piranha

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxFeed = 8 << 20
const maxTotal = 16 << 20
const day = 86400

var errNeedsUpdate = errors.New("保存时将下载并校验规则集")
var invalidFeed = errors.New("请使用公网 HTTPS 订阅地址，不含用户名、密码或片段")

type feedCache struct {
	Data           []byte
	ETag, Modified string
	Checked        int64
	// Persist when the offline copy first became active, so restarting the
	// client cannot postpone the initial check or claim an online update.
	Seeded int64 `json:",omitempty"`
}
type fetchFunc func(context.Context, provider, feedCache) (feedCache, error)

func checkFeedURL(raw string) error {
	u, e := url.Parse(raw)
	if e != nil || len(raw) > 4096 || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" || strings.ContainsAny(raw, "\n\r\x00") {
		return invalidFeed
	}
	name := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !validDomain(name) || !strings.Contains(name, ".") || strings.HasSuffix(name, ".local") || strings.HasSuffix(name, ".localhost") {
		return invalidFeed
	}
	if ip, e := netip.ParseAddr(name); e == nil && !public(ip) {
		return invalidFeed
	}
	if p := u.Port(); p != "" {
		v, err := strconv.ParseUint(p, 10, 16)
		if err != nil || v == 0 {
			return invalidFeed
		}
	}
	return nil
}

// Resolve and connect to exactly the vetted public IPv4. A subsequent DNS
// lookup, system proxy, or redirect must not turn a feed into LAN access.
func (b *RuleBook) feedDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(address)
	if e != nil {
		return nil, invalidFeed
	}
	lookup, dial := net.DefaultResolver.LookupHost, (&net.Dialer{}).DialContext
	// In rule mode, use the actual WireGuard stack without recursing into
	// local DNS aliases or letting a subscription block its own updates.
	if r := b.upstream.Load(); r != nil {
		lookup, dial = r.lookup, r.tunnel
	}
	ips := []string{host}
	if _, err := netip.ParseAddr(host); err != nil {
		ips, e = lookup(ctx, host)
	}
	if e != nil {
		return nil, e
	}
	for _, raw := range ips {
		ip, err := netip.ParseAddr(raw)
		if err != nil || !public(ip.Unmap()) {
			continue
		}
		conn, err := dial(ctx, "tcp4", net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, errors.New("无法访问规则源")
}
func feedHTTP(dial dialFunc) *http.Client {
	return &http.Client{Timeout: 25 * time.Second, Transport: &http.Transport{
		DialContext: dial, MaxResponseHeaderBytes: 64 << 10, DisableKeepAlives: true, TLSHandshakeTimeout: 12 * time.Second,
	}, CheckRedirect: func(r *http.Request, prev []*http.Request) error {
		if len(prev) >= 4 {
			return errors.New("重定向次数过多")
		}
		if r.URL.Host != prev[0].URL.Host {
			r.Header.Del("If-Modified-Since")
			r.Header.Del("If-None-Match")
		}
		return checkFeedURL(r.URL.String())
	}}
}
func downloader(client *http.Client) fetchFunc {
	return func(ctx context.Context, spec provider, prior feedCache) (feedCache, error) {
		if e := checkFeedURL(spec.URL); e != nil {
			return feedCache{}, e
		}
		req, e := http.NewRequestWithContext(ctx, "GET", spec.URL, nil)
		if e != nil {
			return feedCache{}, invalidFeed
		}
		req.Header.Set("User-Agent", "Harbor (Mihomo rules)")
		if len(prior.Data) > 0 {
			if prior.ETag != "" {
				req.Header.Set("If-None-Match", prior.ETag)
			}
			if prior.Modified != "" {
				req.Header.Set("If-Modified-Since", prior.Modified)
			}
		}
		resp, e := client.Do(req)
		if e != nil {
			return feedCache{}, errors.New("下载失败，请检查网络、HTTPS 证书和订阅地址")
		}
		defer resp.Body.Close()
		if resp.StatusCode == 304 && len(prior.Data) > 0 {
			return prior, nil
		}
		if resp.StatusCode != 200 {
			return feedCache{}, fmt.Errorf("订阅服务器返回 HTTP %d", resp.StatusCode)
		}
		limit := maxFeed
		if spec.Size > 0 {
			limit = min(limit, spec.Size)
		}
		data, e := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
		if e != nil || len(bytes.TrimSpace(data)) == 0 || len(data) > limit {
			return feedCache{}, errors.New("下载不完整、为空或超过容量限制")
		}
		return feedCache{Data: data, ETag: resp.Header.Get("ETag"), Modified: resp.Header.Get("Last-Modified")}, nil
	}
}
