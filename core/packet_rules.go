package piranha

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

// In rule mode the client terminates TCP and UDP locally. Its outbound
// sockets are either on the WireGuard stack or on the underlying network.
// The original packet path stays intact in global mode.
type packetBridge struct {
	system  tun.Device
	local   *link
	routes  *router
	mu      sync.RWMutex
	aliases map[binding]netip.Addr
	reverse map[netip.Addr]binding
	start   uint32
	once    sync.Once
}

var aliasSpace = netip.MustParsePrefix("198.18.0.0/15")

func newPacketClient(system tun.Device, bind conn.Bind, profile *ClientProfile, policy *Policy, bypass dialFunc) (*Server, error) {
	var bridge *packetBridge
	tap := system
	if policy != nil {
		if profile == nil || bypass == nil || peerIndex(profile.Address) < 0 {
			system.Close()
			return nil, errProfile
		}
		local, err := newLink()
		if err != nil {
			system.Close()
			return nil, err
		}
		network, err := newStack(netip.MustParseAddr(profile.Address))
		tap = network
		if err != nil {
			local.Close()
			system.Close()
			return nil, err
		}
		bridge = &packetBridge{system: system, local: local,
			routes:  &router{policy, network.lookupHost, network.dialIP, bypass},
			aliases: make(map[binding]netip.Addr), reverse: make(map[netip.Addr]binding), start: rand.Uint32N(1 << 17)}
		local.dial = bridge.dial
		local.ruleLookup = bridge.lookup
	}
	dev := device.NewDevice(tap, bind, device.NewLogger(device.LogLevelSilent, ""))
	s := &Server{dev: dev, began: time.Now(), bridge: bridge}
	if err := dev.Up(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (b *packetBridge) startFlow() {
	b.once.Do(func() {
		go copyFrames(b.system, b.local)
		go copyFrames(b.local, b.system)
	})
}

func copyFrames(to, from tun.Device) {
	// Darwin reserves four bytes before the IP frame for the address family.
	const offset = 4
	sizes := make([]int, 1)
	for {
		data := make([]byte, mtu+offset)
		if _, err := from.Read([][]byte{data}, sizes, offset); err != nil {
			return
		}
		if _, err := to.Write([][]byte{data[:offset+sizes[0]]}, offset); err != nil {
			return
		}
	}
}

// Keep the original hostname for port rules and for re-evaluation after
// a subscription update, even when several domains share an address.
type binding struct {
	host string
	ip   netip.Addr
}

func (b *packetBridge) alias(host string, dst routeTarget) (netip.Addr, error) {
	p := b.routes.policy
	if p.live == nil && !p.flow && p.match("", dst.ip) == dst.route {
		return dst.ip, nil
	}
	key := binding{strings.ToLower(strings.TrimSuffix(host, ".")), dst.ip}
	b.mu.Lock()
	defer b.mu.Unlock()
	if ip, ok := b.aliases[key]; ok {
		return ip, nil
	}
	if len(b.aliases) >= 65536 {
		return netip.Addr{}, errors.New("规则地址已用完，请重新连接")
	}
	index := (b.start + uint32(len(b.aliases))) % (1 << 17)
	ip := netip.AddrFrom4([4]byte{198, 18 + byte(index>>16), byte(index >> 8), byte(index)})
	b.aliases[key] = ip
	b.reverse[ip] = key
	return ip, nil
}

func (b *packetBridge) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	targets, err := b.routes.targets(ctx, host)
	if errors.Is(err, errBlocked) {
		return nil, &net.DNSError{Name: host, Err: "blocked", IsNotFound: true}
	}
	if err != nil {
		return nil, err
	}
	var ips []netip.Addr
	for _, dst := range targets {
		if dst.route == reject || !public(dst.ip) {
			continue
		}
		ip, err := b.alias(host, dst)
		if err != nil {
			return nil, err
		}
		ips = append(ips, ip)
	}
	return ips, nil
}

func (b *packetBridge) dial(ctx context.Context, network, address string) (net.Conn, error) {
	addr, err := netip.ParseAddrPort(address)
	if err != nil {
		return nil, errBlocked
	}
	ip := addr.Addr()
	host := ""
	if aliasSpace.Contains(ip) {
		b.mu.RLock()
		resolved, ok := b.reverse[ip]
		b.mu.RUnlock()
		if !ok {
			return nil, errBlocked
		}
		host, ip = resolved.host, resolved.ip
	}
	dst := routeTarget{ip, b.routes.policy.decide(host, ip, network, addr.Port())}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return b.routes.connect(ctx, network, dst, addr.Port())
}
