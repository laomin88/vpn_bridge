package main

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/skip2/go-qrcode"

	"piranha"
)

func TestWireGuardExport(t *testing.T) {
	secret := command("generate", "", "", 0, 0)
	secret = command("add", "", secret, 0, piranha.MacPeer)
	for _, port := range []int{51820, 65535} {
		call := func(op string, i int) string {
			return command(op, "192.168.120.123/24", secret, port, i)
		}
		for _, peer := range []int{piranha.MacPeer, 4, piranha.AndroidPeer, piranha.IOSPeer} {
			profile := call("conf", peer)
			if !strings.HasPrefix(profile, "[Interface]\n") {
				t.Fatal("missing WireGuard profile")
			}
			image, err := base64.StdEncoding.DecodeString(call("qr", peer))
			if err != nil {
				t.Fatal(err)
			}
			want, err := qrcode.Encode(profile, qrcode.Medium, -8)
			if err != nil || !bytes.Equal(image, want) {
				t.Fatal("QR and file must encode the same credentials and endpoint")
			}
			preview := command("inspect", "", profile, 0, 0)
			if peer == piranha.MacPeer || peer == 4 {
				if preview != "" {
					t.Fatal("mobile client accepted a Mac identity")
				}
			} else if !strings.Contains(preview, "192.168.120.123:") || strings.Contains(strings.ToLower(preview), "key") {
				t.Fatal("unexpected connection preview")
			}
		}
		if command("inspect", "", "http://192.168.120.123:8080/Harbor-Android.apk", 0, 0) != "" {
			t.Fatal("app download QR must not be accepted as a VPN configuration")
		}
		if _, err := base64.StdEncoding.DecodeString(call("qr", 1)); err == nil {
			t.Fatal("unexpected WireGuard QR for the Windows profile")
		}
	}
}

func TestDeviceListDoesNotExportKeys(t *testing.T) {
	name := base64.StdEncoding.EncodeToString([]byte("一台 Mac 🖥"))
	secret := command("add", name, command("generate", "", "", 0, 0), 0, piranha.MacPeer)
	data, err := base64.StdEncoding.DecodeString(command("devices", "", secret, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `[{"id":0,"name":""},{"id":1,"name":""},{"id":2,"name":""},{"id":3,"name":""},{"id":4,"name":"一台 Mac 🖥"}]` {
		t.Fatal("device list should only include IDs and display names")
	}
	for _, op := range []string{"add", "rename", "revoke", "rotate"} {
		if result := command(op, name, secret, 0, -1); strings.HasPrefix(result, "harbor-v2.") || result == "" {
			t.Fatal("invalid operation accepted", op)
		}
	}
}

func TestRuleValidationAndPreview(t *testing.T) {
	rules := command("defaultRules", "", "", 0, 0)
	if rules == "" || command("validateRules", "", rules, 0, 0) != "" {
		t.Fatal("bad default policy")
	}
	if command("previewRules", "EXAMPLE.CN.", rules, 0, 0) != "DIRECT" {
		t.Fatal("wrong rule preview")
	}
	if !strings.Contains(command("validateRules", "", "# header\nDOMAIN,,DIRECT", 0, 0), "第 2 行") {
		t.Fatal("missing validation line")
	}
	if command("prepareRules", "", "", -1, 0) != "" || client != nil {
		t.Fatal("invalid policy should not start client")
	}
}

func TestRuleBookBridge(t *testing.T) {
	if err := command("rulesOpen", t.TempDir(), "MATCH,PROXY", 0, 0); err != "" {
		t.Fatal(err)
	}
	defer book.Store(nil)
	if err := command("validateRules", "", liveRules, 0, 0); err != "" {
		t.Fatal(err)
	}
	raw := `{"interval":86400,"auto":true,"text":"proxy-groups:\n  - name: 🌏 出口\nrules:\n  - DOMAIN,example.org,REJECT\n  - MATCH,🌏 出口"}`
	call := func(op, arg string) string {
		data, err := base64.StdEncoding.DecodeString(command("utf8:"+op, arg, base64.StdEncoding.EncodeToString([]byte(raw)), 0, 0))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if err := call("rulesSave", ""); err != "" {
		t.Fatal(err)
	}
	if !strings.Contains(call("rulesExport", ""), "MATCH,Harbor") || call("rulesPreview", "example.org") != "REJECT" || command("previewRules", "example.org", liveRules, 0, 0) != "REJECT" {
		t.Fatal("rule book and client disagree")
	}
}
