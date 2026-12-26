package piranha

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func secondMacSecret(t *testing.T) string {
	t.Helper()
	s, e := EditDevice(Generate(), "add", "Mac mini", MacPeer)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func TestDeviceManagement(t *testing.T) {
	initial := Generate()
	s := initial
	config := func(secret string) *Config {
		c, e := Configure("192.168.1.1/24", 51820, secret)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	edit := func(op, label string, id int) {
		t.Helper()
		var e error
		s, e = EditDevice(s, op, label, id)
		if e != nil {
			t.Fatal(e)
		}
		if u, e := UpgradeSecret(s); e != nil || u != s {
			t.Fatal("could not reload updated vault")
		}
	}
	for range 2 {
		for kind := range names {
			edit("add", "", kind)
		}
	}
	devices, e := Devices(s)
	if e != nil || len(devices) != 12 {
		t.Fatal("devices missing")
	}
	for i := range names {
		a, _ := config(initial).Profile(i)
		b, _ := config(s).Profile(i)
		if a != b {
			t.Fatal("upgrading invalidated an old profile")
		}
	}
	for i, d := range devices {
		if d.ID != i {
			t.Fatal("lost device IDs")
		}
		p, e := config(s).Profile(i)
		if e != nil || !strings.Contains(p, peerIP(i)) {
			t.Fatal("wrong profile", i)
		}
		if i%peerCount == AndroidPeer || i%peerCount == IOSPeer {
			conf, _ := config(s).MobileProfile(i)
			if _, e := ParseClient(conf); e != nil {
				t.Fatal("mobile import", i, e)
			}
		}
	}
	edit("rename", "手机🔒", 6)
	before, _ := config(s).Profile(6)
	edit("rotate", "", 6)
	after, _ := config(s).Profile(6)
	if before == after {
		t.Fatal("rotated key not changed")
	}
	edit("revoke", "", 6)
	if _, e := config(s).Profile(6); e == nil {
		t.Fatal("revoked export")
	}
	edit("add", "新手机", AndroidPeer)
	next, _ := config(s).Profile(6)
	if next == after || next == "" {
		t.Fatal("reused credentials")
	}
	if _, e := EditDevice(s, "rename", "新手机", 5); e == nil {
		t.Fatal("duplicate name allowed")
	}
	for _, raw := range []string{"harbor-v2.", s[:len(s)-3], s + "abc"} {
		if _, e := UpgradeSecret(raw); e == nil {
			t.Fatal("accepted bad vault")
		}
	}
}

func TestPeerRangeAndSlotReuse(t *testing.T) {
	// Exercise each platform's final host without quadratic key generation.
	v, err := readVault(Generate())
	if err != nil {
		t.Fatal(err)
	}
	for i := peerCount; i < maxPeers-peerCount; i++ {
		v.Devices = append(v.Devices, identity{DeviceInfo{i, ""}, generateKey()})
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	s := vaultPrefix + base64.StdEncoding.EncodeToString(raw)
	for platform := range names {
		s, err = EditDevice(s, "add", "", platform)
		if err != nil {
			t.Fatal(err)
		}
		if _, e := EditDevice(s, "add", "", platform); e == nil {
			t.Fatal("allocated out of range")
		}
	}
	c, e := Configure("192.168.100.8/24", 51820, s)
	if e != nil {
		t.Fatal(e)
	}
	for id := range maxPeers {
		if peerIndex(peerIP(id)) != id {
			t.Fatal("wrong address", id)
		}
		profile, e := c.Profile(id)
		if e != nil || !strings.Contains(profile, peerIP(id)) {
			t.Fatal("unusable device profile", id)
		}
	}
	for _, bad := range []string{"10.66.0.0", gateway, "10.66.0.254", "10.66.0.255", "10.66.1.2", "::ffff:10.66.0.2", "10.66.0.02", "invalid"} {
		if peerIndex(bad) >= 0 {
			t.Fatal("unexpected address", bad)
		}
	}
	s, err = EditDevice(s, "revoke", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	s, err = EditDevice(s, "add", "replacement", MacPeer)
	if err != nil {
		t.Fatal(err)
	}
	current, e := Configure("192.168.100.8/24", 51820, s)
	if e != nil {
		t.Fatal(e)
	}
	if current.keys[1].Equal(c.keys[1]) || !current.keys[5].Equal(c.keys[5]) {
		t.Fatal("slot reuse changed other peers or reused a key")
	}
}
