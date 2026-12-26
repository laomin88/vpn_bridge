package main

import (
	"errors"
	"piranha"
	"sync"
	"sync/atomic"
)

var book atomic.Pointer[piranha.RuleBook]
var opening sync.Mutex

const liveRules = "@harbor-current-v1"

func policyFor(text string) (*piranha.Policy, error) {
	if text != liveRules {
		return piranha.ParseRules(text)
	}
	if b := book.Load(); b != nil {
		return b.Live(), nil
	}
	return nil, errors.New("无法打开本机规则，请检查存储权限")
}

// Downloads run outside the WireGuard command mutex. The native frontends
// call save, refresh and due on worker threads only.
func ruleCommand(op, arg, raw string) string {
	if op == "rulesOpen" {
		opening.Lock()
		defer opening.Unlock()
		if book.Load() == nil {
			b, e := piranha.OpenRuleBook(arg, raw)
			if e != nil {
				return e.Error()
			}
			book.Store(b)
			b.Start()
		}
		return ""
	}
	b := book.Load()
	if b == nil {
		return "本机规则未初始化"
	}
	var err error
	switch op {
	case "rulesState":
		return b.State()
	case "rulesSave":
		err = b.Save(raw)
	case "rulesRefresh":
		err = b.Refresh()
	case "rulesDue":
		err = b.Due()
	case "rulesPreview":
		return b.Preview(raw, arg)
	case "rulesExport":
		return b.Export()
	default:
		return "未知的规则操作"
	}
	if err != nil {
		return err.Error()
	}
	return ""
}
