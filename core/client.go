package piranha

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun"
)

// Only accept the mobile WireGuard dialect emitted by Harbor. Never pass raw
// profile lines into the WireGuard control interface or return keys to the UI.
type ClientProfile struct {
	Address  string `json:"address"`
	Endpoint string `json:"endpoint"`
	DNS      string `json:"dns"`
	MTU      int    `json:"mtu"`
	settings string
}

var errProfile = errors.New("请选择 Harbor 导出的移动端 .conf 文件或二维码")

func ParseClient(text string) (*ClientProfile, error) {
	return parseClient(text, false)
}

func parseClient(text string, mac bool) (*ClientProfile, error) {
	if len(text) > 4096 || strings.IndexByte(text, 0) >= 0 {
		return nil, errProfile
	}
	fields := map[string]string{}
	section := ""
	for raw := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		line, _, _ := strings.Cut(raw, "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if line == "[Interface]" && section == "" {
			section = "interface"
			continue
		}
		if line == "[Peer]" && section == "interface" {
			section = "peer"
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if !ok || v == "" || fields[k] != "" {
			return nil, errProfile
		}
		switch k {
		case "PrivateKey", "Address", "DNS", "MTU":
			if section != "interface" {
				return nil, errProfile
			}
		case "PublicKey", "AllowedIPs", "PersistentKeepalive", "Endpoint":
			if section != "peer" {
				return nil, errProfile
			}
		default:
			return nil, errProfile
		}
		fields[k] = v
	}
	addr, ok := strings.CutSuffix(fields["Address"], "/32")
	i := peerIndex(addr)
	if !ok || i < 0 || (mac && i%peerCount != MacPeer) || (!mac && i%peerCount != AndroidPeer && i%peerCount != IOSPeer) {
		return nil, errProfile
	}
	if fields["DNS"] != gateway || fields["MTU"] != "1280" || fields["AllowedIPs"] != "0.0.0.0/0" || fields["PersistentKeepalive"] != "25" {
		return nil, errProfile
	}
	ep, err := netip.ParseAddrPort(fields["Endpoint"])
	if err != nil || !ep.Addr().Is4() || !ep.Addr().IsPrivate() || ep.Port() < 1024 {
		return nil, errProfile
	}
	key := func(name string) []byte {
		b, err := base64.StdEncoding.Strict().DecodeString(fields[name])
		if err != nil || len(b) != keySize || [keySize]byte(b) == [keySize]byte{} {
			return nil
		}
		return b
	}
	priv, pub := key("PrivateKey"), key("PublicKey")
	if priv == nil || pub == nil {
		return nil, errProfile
	}
	return &ClientProfile{
		Address: strings.TrimSuffix(fields["Address"], "/32"), Endpoint: ep.String(), DNS: gateway, MTU: mtu,
		settings: fmt.Sprintf("private_key=%x\npublic_key=%x\nendpoint=%s\nallowed_ip=0.0.0.0/0\npersistent_keepalive_interval=25\n", priv, pub, ep),
	}, nil
}

// Android supplies its raw VPN descriptor. Apple's packet flow uses a local
// datagram socket pair, preserving the same one-IP-packet-per-read contract.
type clientTun struct {
	file   *os.File
	events chan tun.Event
	once   sync.Once
}

func (t *clientTun) Name() (string, error)    { return "harbor-client", nil }
func (t *clientTun) File() *os.File           { return t.file }
func (*clientTun) BatchSize() int             { return 1 }
func (*clientTun) MTU() (int, error)          { return mtu, nil }
func (t *clientTun) Events() <-chan tun.Event { return t.events }
func (t *clientTun) Close() error {
	t.once.Do(func() { close(t.events); t.file.Close() })
	return nil
}
func (t *clientTun) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	n, err := t.file.Read(bufs[0][offset:])
	if err != nil {
		return 0, err
	}
	sizes[0] = n
	return 1, nil
}
func (t *clientTun) Write(bufs [][]byte, offset int) (int, error) {
	for i, buf := range bufs {
		if len(buf) <= offset || buf[offset]>>4 != 4 {
			continue
		}
		if _, err := t.file.Write(buf[offset:]); err != nil {
			return i, err
		}
	}
	return len(bufs), nil
}

// Prepare the socket before installing a peer so Android can protect it from
// the VPN route before any handshake is transmitted.
func PrepareClient(fd int) (*Server, error) {
	return PrepareWithPolicy(fd, nil, nil)
}
func PrepareWithPolicy(fd int, profile *ClientProfile, policy *Policy) (*Server, error) {
	dup, err := unix.Dup(fd)
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(dup)
	if err = unix.SetNonblock(dup, true); err != nil {
		unix.Close(dup)
		return nil, err
	}
	link := &clientTun{file: os.NewFile(uintptr(dup), "harbor-tun"), events: make(chan tun.Event)}
	return newPacketClient(link, conn.NewDefaultBind(), profile, policy, (&net.Dialer{}).DialContext)
}

func (s *Server) Activate(profile *ClientProfile) error {
	if err := s.dev.IpcSet(profile.settings); err != nil {
		return errors.New("无法应用隧道配置")
	}
	_, after, _ := strings.Cut(profile.settings, "public_key=")
	s.peerKeys[0], _, _ = strings.Cut(after, "\n")
	if s.bridge != nil {
		s.bridge.startFlow()
		s.attachFeeds(s.bridge.routes)
	}
	return nil
}

func (s *Server) SocketFD() (int, error) {
	type ipv4Socket interface{ PeekLookAtSocketFd4() (int, error) }
	if bind, ok := s.dev.Bind().(ipv4Socket); ok {
		return bind.PeekLookAtSocketFd4()
	}
	// Only Android needs to protect the socket.
	return -1, nil
}
