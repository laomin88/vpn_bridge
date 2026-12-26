//go:build darwin && !ios

package piranha

import (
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

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
)

var errMac = errors.New("请选择 Harbor 导出的 macOS 二维码、.conf 或 Clash Verge YAML 文件")

// Only recognize our own single-peer YAML. Reconstruct and compare the complete
// template so arbitrary Clash directives can never become executable settings.
func ParseMac(text string) (*ClientProfile, string, error) {
	if len(text) > 4096 || strings.ContainsRune(text, 0) {
		return nil, "", errMac
	}
	text = strings.TrimSpace(strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n"))
	if strings.HasPrefix(text, "# Harbor") {
		fields := map[string]string{}
		for line := range strings.Lines(text) {
			k, v, ok := strings.Cut(strings.TrimSpace(line), ": ")
			if ok {
				fields[k] = strings.Trim(v, "\"")
			}
		}
		port, err := strconv.Atoi(fields["port"])
		host, priv, pub := fields["server"], fields["private-key"], fields["public-key"]
		peer := peerIndex(fields["ip"])
		if err != nil || peer < 0 || peer%peerCount != MacPeer || strings.TrimSpace(clashProfile(peer, host, port, priv, pub)) != text {
			return nil, "", errMac
		}
		text = nativeProfile(peer, host, port, priv, pub)
	}
	profile, err := parseClient(text, true)
	if err != nil {
		return nil, "", errMac
	}
	// Use the validated keys from the normalized wg-quick text, never arbitrary YAML.
	var priv, pub string
	for line := range strings.Lines(text) {
		line, _, _ = strings.Cut(line, "#")
		k, v, _ := strings.Cut(line, "=")
		switch strings.TrimSpace(k) {
		case "PrivateKey":
			priv = strings.TrimSpace(v)
		case "PublicKey":
			pub = strings.TrimSpace(v)
		}
	}
	ep := netip.MustParseAddrPort(profile.Endpoint)
	peer := peerIndex(profile.Address)
	return profile, clashProfile(peer, ep.Addr().String(), int(ep.Port()), priv, pub), nil
}

// Loopback HTTP/CONNECT proxy. Only explicit DIRECT rules use host sockets.
type Desktop struct {
	tunnel    *Server
	http      *http.Server
	transport *http.Transport
	listener  net.Listener
	ctx       context.Context
	cancel    context.CancelFunc
}

func StartDesktop(profile *ClientProfile, port int) (*Desktop, error) {
	return StartDesktopWithPolicy(profile, port, nil)
}
func StartDesktopWithPolicy(profile *ClientProfile, port int, policy *Policy) (*Desktop, error) {
	if port < 0 || port > 65535 || (port > 0 && port < 1024) {
		return nil, errors.New("端口范围为 1024–65535")
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, errors.New("本地代理端口已被占用，请换一个端口")
	}
	tap, err := newStack(netip.MustParseAddr(profile.Address))
	if err != nil {
		ln.Close()
		return nil, errors.New("无法创建网络接口")
	}
	dev := device.NewDevice(tap, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	s := &Server{dev: dev, began: time.Now()}
	if dev.Up() != nil || s.Activate(profile) != nil {
		ln.Close()
		dev.Close()
		return nil, errors.New("无法启动 WireGuard")
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &Desktop{tunnel: s, listener: ln, ctx: ctx, cancel: cancel}
	routes := router{policy: policy, lookup: tap.lookupHost, tunnel: tap.dialIP, direct: (&net.Dialer{}).DialContext}
	s.attachFeeds(&routes)
	d.transport = &http.Transport{
		DialContext: routes.dialHTTP, IdleConnTimeout: 60 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second, DisableCompression: true,
		// A new HTTP request must not reuse a route from a previous subscription.
		DisableKeepAlives: policy != nil && policy.live != nil,
	}
	d.http = &http.Server{Handler: d, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 65536, BaseContext: func(net.Listener) context.Context { return ctx }}
	go d.http.Serve(ln)
	return d, nil
}
func (d *Desktop) Status() Stats { return d.tunnel.Status() }
func (d *Desktop) Close() {
	d.cancel()
	d.http.Close()
	d.transport.CloseIdleConnections()
	d.tunnel.Close()
}

func stripProxyHeaders(h http.Header) {
	for _, line := range h.Values("Connection") {
		for _, name := range strings.Split(line, ",") {
			h.Del(strings.TrimSpace(name))
		}
	}
	for _, name := range []string{"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection", "Upgrade", "Te", "Trailer", "Transfer-Encoding"} {
		h.Del(name)
	}
}
func (d *Desktop) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		host, port, err := net.SplitHostPort(r.Host)
		n, numberErr := strconv.ParseUint(port, 10, 16)
		if err != nil || numberErr != nil || n == 0 || host == "" {
			http.Error(w, "Invalid CONNECT", 400)
			return
		}
		upstream, err := d.transport.DialContext(r.Context(), "tcp4", r.Host)
		if err != nil {
			http.Error(w, "Tunnel unavailable", 502)
			return
		}
		defer upstream.Close()
		client, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		defer context.AfterFunc(d.ctx, func() { client.Close(); upstream.Close() })()
		if _, err = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
		if n := rw.Reader.Buffered(); n > 0 {
			if _, err = io.CopyN(upstream, rw.Reader, int64(n)); err != nil {
				return
			}
		}
		relayTCP(client, upstream)
		return
	}
	if r.URL.Scheme != "http" || r.URL.Host == "" || r.URL.User != nil {
		http.Error(w, "HTTP proxy only", 400)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.Close = false
	stripProxyHeaders(out.Header)
	resp, err := d.transport.RoundTrip(out)
	if err != nil {
		http.Error(w, "Tunnel unavailable", 502)
		return
	}
	defer resp.Body.Close()
	stripProxyHeaders(resp.Header)
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

// Send each user-requested probe through this exact local proxy. A single
// RoundTrip cannot follow captive portal redirects or bypass the selected policy.
func (d *Desktop) probe(target string, timeout time.Duration, status int, body string) bool {
	ctx, cancel := context.WithTimeout(d.ctx, timeout)
	defer cancel()
	proxy := &url.URL{Scheme: "http", Host: d.listener.Addr().String()}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return false
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	result, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	return err == nil && resp.StatusCode == status && string(result) == body
}

func (d *Desktop) Check() bool {
	return d.probe("http://harbor.test/", 6*time.Second, http.StatusOK, "Harbor VPN connected\n")
}

func (d *Desktop) CheckGoogle() bool {
	return d.probe("https://www.google.com/generate_204", 15*time.Second, http.StatusNoContent, "")
}
