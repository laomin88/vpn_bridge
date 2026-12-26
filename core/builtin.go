package piranha

import (
	_ "embed"
	"strings"
)

// The policy is local. The three public feeds supply data only and cannot
// change the order of the rules, the actions or the selected Harbor peer.
const DefaultRules = `rules:
  - GEOSITE,category-ads-all,REJECT
  - GEOIP,private,DIRECT,no-resolve
  - GEOSITE,cn,DIRECT
  - GEOIP,CN,DIRECT
  - MATCH,Harbor`

const geoBase = "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/"

// Unmodified UTF-8 MetaCubeX snapshots. See THIRD_PARTY_NOTICES.txt.
//
//go:embed builtin/category-ads-all.list
var builtinAds []byte

//go:embed builtin/geosite-cn.list
var builtinDomains []byte

//go:embed builtin/geoip-cn.list
var builtinNetworks []byte

// Only use a seed when all of the provider identity matches. User-defined
// sources with similar names or different formats still require a download.
func packagedData(p provider) []byte {
	if p.Type != "http" || p.Format != "text" {
		return nil
	}
	switch {
	case p.Behavior == "domain" && p.URL == geoBase+"geosite/category-ads-all.list":
		return builtinAds
	case p.Behavior == "domain" && p.URL == geoBase+"geosite/cn.list":
		return builtinDomains
	case p.Behavior == "ipcidr" && p.URL == geoBase+"geoip/cn.list":
		return builtinNetworks
	}
	return nil
}

func offlineProvider(spec provider) ([]byte, error) {
	data := packagedData(spec)
	if len(data) == 0 {
		return nil, errNeedsUpdate
	}
	if spec.Size > 0 && len(data) > spec.Size {
		return nil, errSyntax
	}
	return data, nil
}

func oldTemplate(text string) bool {
	// Match only literal legacy defaults. Leave custom YAML, comments,
	// non-standard ordering, and explicitly saved subscriptions alone.
	switch strings.TrimSpace(text) {
	case previousRules, strings.ReplaceAll(previousRules, ",no-resolve", ""), `DOMAIN-SUFFIX,cn,DIRECT
IP-CIDR,192.168.0.0/16,DIRECT
IP-CIDR,172.16.0.0/12,DIRECT
IP-CIDR,10.0.0.0/8,DIRECT
MATCH,PROXY`:
		return true
	}
	return false
}
