package piranha

import (
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The first four addresses keep their historical assignments. Each additional
// block of four hosts repeats the platform order so a native import can still
// distinguish a phone identity from a desktop one without trusting file names.
const maxPeers = (254 - 1) / peerCount * peerCount
const vaultPrefix = "harbor-v2."

var errVault = errors.New("无法读取设备密钥")

type DeviceInfo struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}
type identity struct {
	DeviceInfo
	Key []byte `json:"key"`
}
type vault struct {
	Server  []byte     `json:"server"`
	Devices []identity `json:"devices"`
}

func peerIndex(address string) int {
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() {
		return -1
	}
	i := int(ip.As4()[3]) - 2
	if i < 0 || i >= maxPeers || address != peerIP(i) {
		return -1
	}
	return i
}
func validLabel(label string) bool {
	return utf8.ValidString(label) && utf8.RuneCountInString(label) <= 32 && strings.TrimSpace(label) == label && strings.IndexFunc(label, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}
func readVault(secret string) (vault, error) {
	var v vault
	if len(secret) > 128*1024 {
		return v, errVault
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, vaultPrefix))
	if err != nil {
		return v, errVault
	}
	if strings.HasPrefix(secret, vaultPrefix) {
		if json.Unmarshal(data, &v) != nil || v.Devices == nil || len(v.Devices) > maxPeers {
			return v, errVault
		}
	} else {
		if len(data) != keyCount*keySize {
			return v, errVault
		}
		v.Server = data[:keySize]
		for i := range names {
			v.Devices = append(v.Devices, identity{DeviceInfo{i, ""}, data[(i+1)*keySize : (i+2)*keySize]})
		}
	}
	ids := map[int]bool{}
	keys := map[string]bool{}
	check := func(key []byte) bool {
		if len(key) != keySize || [keySize]byte(key) == [keySize]byte{} {
			return false
		}
		k, err := ecdh.X25519().NewPrivateKey(key)
		if err != nil {
			return false
		}
		pub := string(k.PublicKey().Bytes())
		if keys[pub] {
			return false
		}
		keys[pub] = true
		return true
	}
	if !check(v.Server) {
		return v, errVault
	}
	for _, d := range v.Devices {
		if d.ID < 0 || d.ID >= maxPeers || ids[d.ID] || !validLabel(d.Name) || !check(d.Key) {
			return v, errVault
		}
		ids[d.ID] = true
	}
	return v, nil
}

func Devices(secret string) ([]DeviceInfo, error) {
	v, err := readVault(secret)
	if err != nil {
		return nil, err
	}
	out := make([]DeviceInfo, 0, len(v.Devices))
	for _, d := range v.Devices {
		out = append(out, d.DeviceInfo)
	}
	return out, nil
}

// EditDevice only prepares a new encrypted-storage payload. Native callers
// persist it first, then apply the public-key delta to a running gateway.
func EditDevice(secret, action, label string, id int) (string, error) {
	v, err := readVault(secret)
	if err != nil {
		return "", err
	}
	label = strings.TrimSpace(label)
	if !validLabel(label) {
		return "", errors.New("名称最多 32 个字符，请勿使用控制字符")
	}
	find := func(n int) int { return slices.IndexFunc(v.Devices, func(d identity) bool { return d.ID == n }) }
	if action == "add" {
		if id < 0 || id >= peerCount {
			return "", errVault
		}
		for id < maxPeers && find(id) >= 0 {
			id += peerCount
		}
		if id >= maxPeers {
			return "", errors.New("该平台的隧道地址已用完，请先移除不用的设备")
		}
	}
	i := find(id)
	if i < 0 && action != "add" {
		return "", errVault
	}
	switch action {
	case "add", "rename":
		for _, d := range v.Devices {
			if d.ID != id && label != "" && strings.EqualFold(d.Name, label) {
				return "", errors.New("此设备名已使用")
			}
		}
		if action == "add" {
			v.Devices = append(v.Devices, identity{DeviceInfo{id, label}, generateKey()})
		} else {
			v.Devices[i].Name = label
		}
	case "rotate":
		v.Devices[i].Key = generateKey()
	case "revoke":
		v.Devices = slices.Delete(v.Devices, i, i+1)
	default:
		return "", errVault
	}
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return vaultPrefix + base64.StdEncoding.EncodeToString(data), nil
}

func (v vault) privateKeys() map[int]*ecdh.PrivateKey {
	keys := make(map[int]*ecdh.PrivateKey, len(v.Devices)+1)
	keys[0], _ = ecdh.X25519().NewPrivateKey(v.Server)
	for _, d := range v.Devices {
		keys[d.ID+1], _ = ecdh.X25519().NewPrivateKey(d.Key)
	}
	return keys
}

// Under the mobile bridge lock, retain live sessions for unchanged peers.
// Private keys never enter the WireGuard peer update command.
func (s *Server) SyncDevices(secret string) error {
	if s == nil {
		return nil
	}
	v, err := readVault(secret)
	if err != nil {
		return err
	}
	keys := v.privateKeys()
	if s.gatewayKey != string(keys[0].PublicKey().Bytes()) {
		return errVault
	}
	var next [maxPeers]string
	var commands strings.Builder
	for i, previous := range s.peerKeys {
		if key := keys[i+1]; key != nil {
			next[i] = hex.EncodeToString(key.PublicKey().Bytes())
		}
		if next[i] == previous {
			continue
		}
		if previous != "" {
			fmt.Fprintf(&commands, "public_key=%s\nremove=true\n", previous)
		}
		if next[i] != "" {
			fmt.Fprintf(&commands, "public_key=%s\nallowed_ip=%s/32\n", next[i], peerIP(i))
		}
	}
	if commands.Len() > 0 {
		if err := s.dev.IpcSet(commands.String()); err != nil {
			return err
		}
	}
	s.peerKeys = next
	return nil
}
