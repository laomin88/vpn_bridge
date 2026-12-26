// Package piranha runs a WireGuard gateway without requiring a system TUN or root.
package piranha

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"golang.zx2c4.com/wireguard/device"
)

const (
	mtu     = 1280
	gateway = "10.66.0.1"
)

// Peer order is persisted. Only append new entries so upgrades keep the
// original credentials and tunnel addresses intact.
const MacPeer = 0
const AndroidPeer = 2
const IOSPeer = 3

var names = [...]string{"macOS / Clash Verge", "Windows / Mihomo", "Android / Clash Meta", IOSPeer: "iOS / WireGuard"}

const (
	peerCount = len(names)
	keyCount  = 1 + peerCount // server, then one key per client
	keySize   = 32
)

// The native apps persist the resulting bundle in platform-protected storage
// before starting the server or exporting any profile.
func Generate() string { return completeBundle(nil) }

func UpgradeSecret(secret string) (string, error) {
	if strings.HasPrefix(secret, vaultPrefix) {
		if _, err := readVault(secret); err != nil {
			return "", err
		}
		return secret, nil
	}
	keys, err := base64.StdEncoding.DecodeString(secret)
	// 1.0 stored three keys, 1.1 added Android, 1.2 added iOS.
	if err != nil || len(keys)%keySize != 0 || len(keys) < 3*keySize || len(keys) > keyCount*keySize {
		return "", errors.New("无法读取密钥，请在设置中重置")
	}
	return completeBundle(keys), nil
}

func completeBundle(keys []byte) string {
	for len(keys) < keyCount*keySize {
		keys = append(keys, generateKey()...)
	}
	return base64.StdEncoding.EncodeToString(keys)
}

func generateKey() []byte {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	raw := key.Bytes()
	// Use the canonical encoding expected by WireGuard configuration tools.
	raw[0] &= 248
	raw[31] = raw[31]&127 | 64
	return raw
}

type Config struct {
	network netip.Prefix
	port    uint16
	keys    map[int]*ecdh.PrivateKey
}

func Configure(address string, port int, secret string) (*Config, error) {
	prefix, err := netip.ParsePrefix(address)
	// The native apps enumerate private LAN addresses. The iOS Simulator
	// additionally offers a host-only endpoint for local integration tests.
	local := address == "127.0.0.1/8"
	if err != nil || (!local && !privateNetwork(prefix)) {
		return nil, errors.New("请选择局域网 IPv4 地址")
	}
	if port < 1024 || port > 65535 {
		return nil, errors.New("端口范围为 1024–65535")
	}
	v, err := readVault(secret)
	if err != nil {
		return nil, err
	}
	c := &Config{network: prefix, port: uint16(port), keys: v.privateKeys()}
	return c, nil
}

func privateNetwork(prefix netip.Prefix) bool {
	if !prefix.Addr().Is4() || !prefix.Addr().IsPrivate() {
		return false
	}
	switch prefix.Addr().As4()[0] {
	case 10:
		return prefix.Bits() >= 8
	case 172:
		return prefix.Bits() >= 12
	case 192:
		return prefix.Bits() >= 16
	}
	return false
}

func peerIP(i int) string { return fmt.Sprintf("10.66.0.%d", i+2) }

func (c *Config) Profile(i int) (string, error) {
	if i < 0 || i >= maxPeers || c.keys[i+1] == nil {
		return "", errors.New("未知客户端")
	}
	encode := base64.StdEncoding.EncodeToString
	if i%peerCount == IOSPeer {
		return c.MobileProfile(i)
	}
	return clashProfile(i, c.network.Addr().String(), int(c.port), encode(c.keys[i+1].Bytes()), encode(c.keys[0].PublicKey().Bytes())), nil
}

func clashProfile(i int, address string, port int, private, public string) string {
	return fmt.Sprintf(`# Harbor · %s — contains a private key. Keep this file private.
mixed-port: 7890
allow-lan: false
mode: rule
log-level: warning
ipv6: false

proxies:
  - name: Harbor-WireGuard
    type: wireguard
    server: %s
    port: %d
    ip: %s
    private-key: "%s"
    public-key: "%s"
    udp: true
    mtu: %d
    persistent-keepalive: 25

proxy-groups:
  - name: Harbor
    type: select
    proxies:
      - Harbor-WireGuard

dns:
  enable: true
  ipv6: false
  enhanced-mode: fake-ip
  nameserver:
    - "tcp://%s#Harbor-WireGuard"

rules:
  - IP-CIDR,%s/32,Harbor,no-resolve
  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
  - MATCH,Harbor
`, names[i%peerCount], address, port, peerIP(i), private, public, mtu, gateway, gateway)
}

func (c *Config) MobileProfile(i int) (string, error) {
	if i < 0 || i >= maxPeers || i%peerCount == 1 || c.keys[i+1] == nil {
		return "", errors.New("该设备没有原生配置")
	}
	encode := base64.StdEncoding.EncodeToString
	return nativeProfile(i, c.network.Addr().String(), int(c.port), encode(c.keys[i+1].Bytes()), encode(c.keys[0].PublicKey().Bytes())), nil
}
func nativeProfile(i int, address string, port int, private, public string) string {
	return fmt.Sprintf(`[Interface]
PrivateKey = %s
Address = %s/32
DNS = %s
MTU = %d

[Peer]
PublicKey = %s
Endpoint = %s:%d
AllowedIPs = 0.0.0.0/0
PersistentKeepalive = 25
`, private, peerIP(i), gateway, mtu, public, address, port)
}

type Server struct {
	bridge     *packetBridge
	feedRoute  *router
	dev        *device.Device
	began      time.Time
	gatewayKey string
	peerKeys   [maxPeers]string
}
type Stats struct {
	Running          bool            `json:"running"`
	Uptime           int64           `json:"uptime"`
	Sent             int64           `json:"sent"`
	Received         int64           `json:"received"`
	Handshake        [maxPeers]int64 `json:"handshake"`
	ActivePeers      [maxPeers]bool  `json:"activePeers"`
	ConnectedDevices int             `json:"connectedDevices"`
}

// WireGuard has no disconnect event. Count each configured identity once,
// using the same time sample for the total and all device indicators.
func (s *Stats) updatePeerActivity(now int64) {
	s.ConnectedDevices = 0
	for i, last := range s.Handshake {
		s.ActivePeers[i] = s.Running && last > 0 && last <= now && last > now-180
		if s.ActivePeers[i] {
			s.ConnectedDevices++
		}
	}
}

func (c *Config) Start() (*Server, error) {
	link, err := newLink()
	if err != nil {
		return nil, err
	}
	return c.start(link)
}

func (c *Config) start(link *link) (*Server, error) {
	dev := device.NewDevice(link, &lanBind{prefix: c.network}, device.NewLogger(device.LogLevelSilent, ""))
	s := &Server{dev: dev, began: time.Now()}
	var config strings.Builder
	fmt.Fprintf(&config, "private_key=%x\nlisten_port=%d\n", c.keys[0].Bytes(), c.port)
	s.gatewayKey = string(c.keys[0].PublicKey().Bytes())
	for i := range s.peerKeys {
		if c.keys[i+1] == nil {
			continue
		}
		s.peerKeys[i] = hex.EncodeToString(c.keys[i+1].PublicKey().Bytes())
		fmt.Fprintf(&config, "public_key=%s\nallowed_ip=%s/32\n", s.peerKeys[i], peerIP(i))
	}
	if err := dev.IpcSet(config.String()); err != nil {
		dev.Close()
		return nil, errors.New("WireGuard 配置失败")
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		return nil, fmt.Errorf("无法监听，请检查地址或更换端口 (%w)", err)
	}
	return s, nil
}
func (s *Server) attachFeeds(r *router) {
	if r.policy != nil && r.policy.live != nil {
		s.feedRoute = r
		r.policy.live.upstream.Store(r)
	}
}

func (s *Server) Close() {
	if r := s.feedRoute; r != nil {
		r.policy.live.upstream.CompareAndSwap(r, nil)
	}
	if b := s.bridge; b != nil {
		b.system.Close()
		b.local.Close()
	}
	s.dev.Close()
}

func (s *Server) Status() Stats {
	if s == nil {
		return Stats{}
	}
	stats := Stats{Running: true, Uptime: int64(time.Since(s.began).Seconds())}
	info, _ := s.dev.IpcGet()
	peer := -1
	for line := range strings.SplitSeq(info, "\n") {
		field, value, _ := strings.Cut(line, "=")
		switch field {
		case "public_key":
			peer = -1
			for i, k := range s.peerKeys {
				if k == value {
					peer = i
				}
			}
		case "last_handshake_time_sec", "tx_bytes", "rx_bytes":
			n, _ := strconv.ParseInt(value, 10, 64)
			switch field {
			case "last_handshake_time_sec":
				if peer >= 0 {
					stats.Handshake[peer] = n
				}
			case "tx_bytes":
				stats.Sent += n
			case "rx_bytes":
				stats.Received += n
			}
		}
	}
	stats.updatePeerActivity(time.Now().Unix())
	return stats
}
