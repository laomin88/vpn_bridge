//go:build darwin && !ios

package main

/*
#include <stdlib.h>
*/
import "C"
import (
	"encoding/json"
	"piranha"
)

var desktop *piranha.Desktop
var global *piranha.Global

//export HarborMac
func HarborMac(op, raw *C.char, port C.int) *C.char {
	lock.Lock()
	operation := C.GoString(op)
	if operation == "check" || operation == "checkGoogle" {
		current, full := desktop, global
		lock.Unlock()
		if operation == "checkGoogle" {
			if current != nil && current.CheckGoogle() {
				return C.CString("ok")
			}
			return C.CString("")
		}
		if (current != nil && current.Check()) || (full != nil && full.Check()) {
			return C.CString("ok")
		}
		return C.CString("")
	}
	defer lock.Unlock()
	return C.CString(macCommand(operation, C.GoString(raw), int(port)))
}
func macCommand(op, raw string, port int) string {
	switch op {
	case "tunState":
		if global == nil {
			return ""
		}
		data, _ := json.Marshal(global.State())
		return string(data)
	case "stop":
		if global != nil {
			global.Close()
			global = nil
		}
		if desktop != nil {
			desktop.Close()
			desktop = nil
		}
		return ""
	case "status":
		var stats piranha.Stats
		if desktop != nil {
			stats = desktop.Status()
		} else if global != nil {
			stats = global.Status()
		}
		b, _ := json.Marshal(stats)
		return string(b)
	}
	var policy *piranha.Policy
	if op == "connectRules" || op == "tunRules" {
		var data struct{ Profile, Rules string }
		if json.Unmarshal([]byte(raw), &data) != nil {
			return "无法读取代理设置"
		}
		parsed, e := policyFor(data.Rules)
		if e != nil {
			return e.Error()
		}
		policy = parsed
		raw = data.Profile
		if op == "connectRules" {
			op = "connect"
		} else {
			op = "tun"
		}
	}
	p, yaml, err := piranha.ParseMac(raw)
	if err != nil {
		if op == "connect" || op == "tun" {
			return err.Error()
		}
		return ""
	}
	switch op {
	case "inspect":
		b, _ := json.Marshal(p)
		return string(b)
	case "yaml":
		return yaml
	case "tun":
		if desktop != nil || global != nil || server != nil || client != nil {
			return "请先停止当前连接。"
		}
		global, err = piranha.StartGlobalWithPolicy(p, policy)
		if err != nil {
			return err.Error()
		}
		return ""
	case "connect":
		if global != nil || desktop != nil || server != nil || client != nil || port < 1024 {
			return "请先停止当前连接并检查代理端口"
		}
		desktop, err = piranha.StartDesktopWithPolicy(p, port, policy)
		if err != nil {
			return err.Error()
		}
		return ""
	}
	return "无效操作"
}
