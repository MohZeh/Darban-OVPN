// Package geo makes the lists of Settings > Blocked destinations: the IPv4 ranges of the countries VPN clients
// cannot reach through this server, and the names DNS on this server refuses. It downloads them, checks every line,
// and writes each list in one step, so a reader sees the last list or the new one, never half of one.
//
// Everything downloaded is data: each line must be an address range or a name, and nothing else in it is used. The
// folder a list comes from is given by the manager in Bash from its own code, never by an API, a panel or a bot.
package geo

import (
	"fmt"
	"math/bits"
	"net/netip"
	"sort"
	"strings"
)

// Refused is a list or an entry the tool will not use. Its reason is for the owner to read, and the command exits
// with status 2 after printing it alone.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return r.Reason }

func refuse(format string, args ...any) error {
	return &Refused{Reason: fmt.Sprintf(format, args...)}
}

// Net is an IPv4 range: its first address and the length of its prefix.
type Net struct {
	Addr uint32
	Bits int
}

func (n Net) first() uint32 { return n.Addr }

func (n Net) last() uint32 {
	if n.Bits == 0 {
		return ^uint32(0)
	}
	return n.Addr | (^uint32(0) >> uint(n.Bits))
}

// Size is the number of addresses in the range.
func (n Net) Size() uint64 { return uint64(1) << uint(32-n.Bits) }

func (n Net) String() string {
	return fmt.Sprintf("%s/%d", addrString(n.Addr), n.Bits)
}

// Mask is the netmask of the range, as OpenVPN writes it.
func (n Net) Mask() string {
	if n.Bits == 0 {
		return "0.0.0.0"
	}
	return addrString(^uint32(0) << uint(32-n.Bits))
}

func addrString(a uint32) string {
	return fmt.Sprintf("%d.%d.%d.%d", a>>24, a>>16&0xff, a>>8&0xff, a&0xff)
}

// parseNet reads "a.b.c.d" or "a.b.c.d/n". With strict, a range whose address has bits set beyond the prefix is
// refused; without it, they are cleared. Leading zeros, zones, IPv6 and every other form are refused.
func parseNet(text string, strict bool) (Net, bool) {
	addrPart, bitsPart, hasBits := strings.Cut(text, "/")
	addr, err := netip.ParseAddr(addrPart)
	if err != nil || !addr.Is4() {
		return Net{}, false
	}
	prefix := 32
	if hasBits {
		if bitsPart == "" || len(bitsPart) > 2 || (len(bitsPart) == 2 && bitsPart[0] == '0') {
			return Net{}, false
		}
		prefix = 0
		for _, c := range []byte(bitsPart) {
			if c < '0' || c > '9' {
				return Net{}, false
			}
			prefix = prefix*10 + int(c-'0')
		}
		if prefix > 32 {
			return Net{}, false
		}
	}
	b := addr.As4()
	value := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	n := Net{Addr: value, Bits: prefix}
	masked := Net{Bits: prefix}
	if prefix > 0 {
		masked.Addr = value &^ (^uint32(0) >> uint(prefix))
	}
	if strict && masked.Addr != value {
		return Net{}, false
	}
	n.Addr = masked.Addr
	return n, true
}

// Ranges no client is kept from: addresses that never go out to the internet.
var special = func() []Net {
	var out []Net
	for _, text := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/29", "192.0.0.170/31", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "255.255.255.255/32",
	} {
		n, ok := parseNet(text, true)
		if !ok {
			panic("geo: bad special range " + text)
		}
		out = append(out, n)
	}
	return out
}()

var multicast = Net{Addr: 0xE0000000, Bits: 4}

func (n Net) within(outer Net) bool {
	return n.first() >= outer.first() && n.last() <= outer.last()
}

// Blockable is a range a VPN client can be kept from: a public one, not shorter than /8.
func Blockable(n Net) bool {
	if n.Bits < 8 || n.within(multicast) {
		return false
	}
	for _, s := range special {
		if n.within(s) {
			return false
		}
	}
	return true
}

// collapse merges overlapping and adjacent ranges into the fewest ranges, sorted by address.
func collapse(nets []Net) []Net {
	type span struct{ lo, hi uint64 }
	spans := make([]span, 0, len(nets))
	for _, n := range nets {
		spans = append(spans, span{uint64(n.first()), uint64(n.last())})
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].lo != spans[j].lo {
			return spans[i].lo < spans[j].lo
		}
		return spans[i].hi < spans[j].hi
	})
	var merged []span
	for _, s := range spans {
		if k := len(merged); k > 0 && s.lo <= merged[k-1].hi+1 {
			if s.hi > merged[k-1].hi {
				merged[k-1].hi = s.hi
			}
			continue
		}
		merged = append(merged, s)
	}
	var out []Net
	for _, s := range merged {
		lo := s.lo
		for lo <= s.hi {
			size := uint64(1) << 32
			if lo != 0 {
				size = lo & -lo
			}
			for size > s.hi-lo+1 {
				size >>= 1
			}
			out = append(out, Net{Addr: uint32(lo), Bits: 32 - (bits.Len64(size) - 1)})
			lo += size
		}
	}
	return out
}

func totalAddresses(nets []Net) uint64 {
	var sum uint64
	for _, n := range nets {
		sum += n.Size()
	}
	return sum
}

func isSpace(c byte) bool {
	return c == ' ' || (c >= '\t' && c <= '\r') || (c >= 0x1c && c <= 0x1f)
}

func trim(s string) string {
	for len(s) > 0 && isSpace(s[0]) {
		s = s[1:]
	}
	for len(s) > 0 && isSpace(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	return s
}

// lines splits at every kind of line break a text file has, so a list made with CR or CRLF is read the same.
func lines(text string) []string {
	var out []string
	start := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '\n' || c == '\r' || c == '\v' || c == '\f' || (c >= 0x1c && c <= 0x1e) {
			out = append(out, text[start:i])
			if c == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	if start < len(text) {
		out = append(out, text[start:])
	}
	return out
}

// Lines that are not a range, such as a header, are allowed up to this share of a list.
const maxBadShare = 0.01

// ParseRanges returns the blockable IPv4 ranges of a list. IPv6 ranges and comments are skipped; too many other
// lines refuse the whole list.
func ParseRanges(text, name string) ([]Net, error) {
	var found []Net
	bad, count := 0, 0
	for _, raw := range lines(text) {
		line := trim(raw)
		if line == "" || line[0] == '#' {
			continue
		}
		count++
		if strings.Contains(line, ":") {
			continue
		}
		n, ok := parseNet(line, false)
		if !ok {
			bad++
			continue
		}
		if Blockable(n) {
			found = append(found, n)
		}
	}
	if count > 0 && float64(bad)/float64(count) > maxBadShare {
		return nil, refuse("%s: %d of its %d lines are not address ranges", name, bad, count)
	}
	return found, nil
}

// Entry is the range a typed address or range stands for, such as 203.0.114.0/24; refused when it cannot be
// blocked.
func Entry(value string) (Net, error) {
	n, ok := parseNet(value, false)
	if !ok {
		return Net{}, refuse("not an IPv4 address or range")
	}
	if n.Bits < 8 {
		return Net{}, refuse("a range larger than /8 would block too much")
	}
	if !Blockable(n) {
		return Net{}, refuse("a private or special address never goes out to the internet, so it needs no block")
	}
	return n, nil
}
