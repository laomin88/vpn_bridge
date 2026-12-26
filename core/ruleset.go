package piranha

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/bits"
	"net/netip"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// Group large domain lists and IPv4 prefixes into indexed lookups. In a
// RULE-SET every matching member has the same action.
type ruleSet struct {
	domains  map[string]uint8
	prefixes map[netip.Prefix]bool
	widths   []int
	other    []rule
}

func (s *ruleSet) domain(host string) bool {
	for h := host; h != ""; {
		v := s.domains[h]
		if h == host && v&1 != 0 || h != host && v&2 != 0 {
			return true
		}
		_, h, _ = strings.Cut(h, ".")
	}
	return false
}
func (s *ruleSet) ip(a netip.Addr) bool {
	for _, b := range s.widths {
		if s.prefixes[netip.PrefixFrom(a, b).Masked()] {
			return true
		}
	}
	return false
}
func (c *compiler) makeSet(spec provider, data []byte) (*ruleSet, error) {
	items, err := spec.items(data)
	if err != nil {
		return nil, err
	}
	c.items += len(items)
	if len(items) == 0 || c.items > maxItems {
		return nil, errors.New("规则集为空或合计超过 35 万条")
	}
	s := &ruleSet{prefixes: map[netip.Prefix]bool{}}
	capacity := 0
	if spec.Behavior == "domain" {
		capacity = len(items)
	}
	s.domains = make(map[string]uint8, capacity)
	var widths [33]bool
	for _, item := range items {
		var r rule
		switch spec.Behavior {
		case "domain":
			name := strings.ToLower(strings.TrimSuffix(item, "."))
			flag := uint8(1)
			if strings.HasPrefix(name, "+.") {
				flag = 3
				name = name[2:]
			} else if strings.HasPrefix(name, ".") {
				flag = 2
				name = name[1:]
			}
			if !validDomain(strings.ReplaceAll(name, "*", "x")) {
				return nil, errors.New("规则集中含有无效域名")
			}
			if strings.Contains(name, "*") {
				if len(s.other) >= 4096 {
					return nil, errors.New("通配域名过多")
				}
				s.other = append(s.other, rule{kind: "PATTERN", pattern: name, flags: flag})
			} else {
				s.domains[name] |= flag
			}
			continue
		case "ipcidr":
			pre, e := netip.ParsePrefix(item)
			if e != nil {
				return nil, errors.New("规则集中含有无效网段")
			}
			r = rule{kind: "IP-CIDR", prefix: pre.Masked()}
		case "classical":
			r, err = c.parse(item, true)
			if err != nil {
				return nil, err
			}
		default:
			return nil, errSyntax
		}
		switch {
		case r.kind == "DOMAIN":
			s.domains[r.pattern] |= 1
		case r.kind == "DOMAIN-SUFFIX":
			s.domains[r.pattern] |= 3
		case r.kind == "IP-CIDR" && !r.noResolve:
			if r.prefix.Addr().Is4() {
				widths[r.prefix.Bits()] = true
				s.prefixes[r.prefix] = true
			}
		default:
			if len(s.other) >= 10000 {
				return nil, errors.New("非索引规则超过 10000 条")
			}
			s.other = append(s.other, r)
		}
	}
	for n, ok := range widths {
		if ok {
			s.widths = append(s.widths, n)
		}
	}
	return s, nil
}
func matchPattern(h, pat string, flags uint8) bool {
	for h != "" {
		i, j := strings.LastIndexByte(h, '.'), strings.LastIndexByte(pat, '.')
		if pat[j+1:] != "*" && pat[j+1:] != h[i+1:] {
			return false
		}
		if j < 0 {
			return i < 0 && flags&1 != 0 || i >= 0 && flags&2 != 0
		}
		if i < 0 {
			return false
		}
		h, pat = h[:i], pat[:j]
	}
	return false
}

// MRS v1 is a zstd stream with a big-endian header, followed by address
// ranges or a breadth-first trie of reversed domain names. Do not trust
// counts, offsets or compressed sizes supplied by a subscription.
var badMRS = errors.New("MRS 规则集损坏、过大或类型不匹配")

func readMRS(data []byte, behavior string) ([]string, error) {
	dec, e := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(16<<20), zstd.WithDecoderMaxWindow(8<<20))
	if e != nil {
		return nil, badMRS
	}
	defer dec.Close()
	b, e := dec.DecodeAll(data, nil)
	if e != nil || len(b) < 30 || !bytes.Equal(b[:4], []byte("MRS\x01")) || behavior != "domain" && behavior != "ipcidr" || b[4] > 1 || (b[4] == 0) != (behavior == "domain") {
		return nil, badMRS
	}
	n, skip := binary.BigEndian.Uint64(b[5:]), binary.BigEndian.Uint64(b[13:])
	if n == 0 || n > maxItems || skip > uint64(len(b)-30) || b[21+skip] != 1 {
		return nil, badMRS
	}
	b = b[22+skip:]
	take := func(unit int) []byte {
		if len(b) < 8 {
			return nil
		}
		size := binary.BigEndian.Uint64(b)
		b = b[8:]
		if size > uint64(len(b)/unit) {
			return nil
		}
		k := int(size) * unit
		v := b[:k]
		b = b[k:]
		return v
	}
	var out []string
	if behavior == "ipcidr" {
		ranges := take(32)
		if len(b) > 0 || len(ranges) == 0 {
			return nil, badMRS
		}
		for len(ranges) > 0 {
			lo := netip.AddrFrom16([16]byte(ranges)).Unmap()
			hi := netip.AddrFrom16([16]byte(ranges[16:])).Unmap()
			ranges = ranges[32:]
			if lo.BitLen() != hi.BitLen() || lo.Compare(hi) > 0 {
				return nil, badMRS
			}
			if !lo.Is4() {
				continue
			}
			left, right := addrValue(lo), addrValue(hi)
			for left <= right {
				power := min(bits.TrailingZeros64(left), bits.Len64(right-left+1)-1)
				var v [4]byte
				binary.BigEndian.PutUint32(v[:], uint32(left))
				out = append(out, netip.PrefixFrom(netip.AddrFrom4(v), 32-power).String())
				if len(out) > maxItems {
					return nil, badMRS
				}
				left += 1 << power
			}
		}
		return out, nil
	}
	leaves, bitmap, letters := take(8), take(8), take(1)
	if len(b) != 0 || len(letters) == 0 || len(letters) > 5000000 || len(leaves)*8 < len(letters)+1 || len(bitmap)*8 < len(letters)*2+1 {
		return nil, badMRS
	}
	bit := func(a []byte, i int) bool { return a[(i/64)*8+7-(i/8)%8]&(1<<(i%8)) != 0 }
	parent := make([]int32, len(letters)+1)
	var word [256]byte
	node, total := 0, 0
	for idx := 0; idx <= len(letters); idx++ {
		if idx > node {
			return nil, badMRS
		}
		for !bit(bitmap, idx+node) {
			if node >= len(letters) {
				return nil, badMRS
			}
			node++
			parent[node] = int32(idx)
			if bit(leaves, node) {
				k := 0
				for cur := node; cur != 0; cur = int(parent[cur]) {
					if k == len(word) {
						return nil, badMRS
					}
					word[k] = letters[cur-1]
					k++
				}
				total += k
				if total > 16<<20 || len(out) >= maxItems {
					return nil, badMRS
				}
				// MRS encodes a suffix-only wildcard as "+." and independently
				// stores the root if it is supposed to match as well.
				out = append(out, strings.TrimPrefix(string(word[:k]), "+"))
			}
		}
	}
	if node != len(letters) || len(out) == 0 {
		return nil, badMRS
	}
	return out, nil
}
func addrValue(ip netip.Addr) uint64 { a := ip.As4(); return uint64(binary.BigEndian.Uint32(a[:])) }
