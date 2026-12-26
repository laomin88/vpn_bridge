// One C entry point, shared by Swift and the small Android JNI shim.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"sync"

	"github.com/skip2/go-qrcode"

	"piranha"
)

var (
	lock   sync.Mutex
	server *piranha.Server
	client *piranha.Server
)

func command(op, address, key string, port, peer int) string {
	if strings.HasPrefix(op, "utf8:rules") {
		buf, e := base64.StdEncoding.DecodeString(key)
		if e != nil {
			return ""
		}
		result := ruleCommand(strings.TrimPrefix(op, "utf8:"), address, string(buf))
		return base64.StdEncoding.EncodeToString([]byte(result))
	}
	if strings.HasPrefix(op, "rules") {
		return ruleCommand(op, address, key)
	}
	lock.Lock()
	defer lock.Unlock()
	switch op {
	case "defaultRules":
		return piranha.DefaultRules
	case "validateRules", "previewRules":
		policy, err := policyFor(key)
		if err != nil {
			return err.Error()
		}
		if op == "previewRules" {
			return policy.Preview(address)
		}
		return ""
	case "generate":
		return piranha.Generate()
	case "upgrade":
		// Empty means unreadable. Never return an error message as key material.
		value, _ := piranha.UpgradeSecret(key)
		return value
	case "devices":
		list, err := piranha.Devices(key)
		if err != nil {
			return ""
		}
		b, _ := json.Marshal(list)
		return base64.StdEncoding.EncodeToString(b)
	case "add", "rename", "rotate", "revoke":
		name, err := base64.StdEncoding.DecodeString(address)
		if err != nil {
			return "名称无效"
		}
		value, err := piranha.EditDevice(key, op, string(name), peer)
		if err != nil {
			return err.Error()
		}
		return value
	case "syncDevices":
		if err := server.SyncDevices(key); err != nil {
			if server != nil {
				server.Close()
				server = nil
			}
			return "配置已保存，服务已停止，请重启服务"
		}
		return ""
	case "status":
		b, _ := json.Marshal(server.Status())
		return string(b)
	case "inspect":
		cfg, err := piranha.ParseClient(key)
		if err != nil {
			return ""
		}
		b, _ := json.Marshal(cfg)
		return string(b)
	case "prepare", "prepareRules":
		if client != nil || server != nil {
			return ""
		}
		var err error
		if op == "prepareRules" {
			cfg, e := piranha.ParseClient(key)
			if e != nil {
				return ""
			}
			policy, e := policyFor(address)
			if e != nil {
				return ""
			}
			client, err = piranha.PrepareWithPolicy(port, cfg, policy)
		} else {
			client, err = piranha.PrepareClient(port)
		}
		if err != nil {
			return ""
		}
		fd, err := client.SocketFD()
		if err != nil {
			client.Close()
			client = nil
			return ""
		}
		return strconv.Itoa(fd)
	case "activate":
		cfg, err := piranha.ParseClient(key)
		if err != nil || client == nil || client.Activate(cfg) != nil {
			return "无法启动隧道，请重新导入配置"
		}
		return ""
	case "clientStatus":
		b, _ := json.Marshal(client.Status())
		return string(b)
	case "disconnect":
		if client != nil {
			client.Close()
			client = nil
		}
		return ""
	case "stop":
		if server != nil {
			server.Close()
			server = nil
		}
		return ""
	case "start", "profile", "conf", "qr":
		c, err := piranha.Configure(address, port, key)
		if err != nil {
			return err.Error()
		}
		if op != "start" {
			var profile string
			if op == "profile" {
				profile, err = c.Profile(peer)
			} else {
				profile, err = c.MobileProfile(peer)
			}
			if err != nil {
				return err.Error()
			}
			if op != "qr" {
				return profile
			}
			// Negative size requests a fixed number of pixels per module.
			png, err := qrcode.Encode(profile, qrcode.Medium, -8)
			if err != nil {
				return "无法生成二维码，请导出文件"
			}
			return base64.StdEncoding.EncodeToString(png)
		}
		if server != nil || client != nil {
			return "请先停止正在运行的服务"
		}
		server, err = c.Start()
		if err != nil {
			return err.Error()
		}
		return ""
	default:
		return "未知操作"
	}
}

//export HarborCall
func HarborCall(op, address, key *C.char, port, peer C.int) *C.char {
	return C.CString(command(C.GoString(op), C.GoString(address), C.GoString(key), int(port), int(peer)))
}

func main() {}
