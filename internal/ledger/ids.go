package ledger

import (
	"crypto/rand"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// IDLetters are the characters of a new client's ID: digits and lower-case letters, without those a person reads as
// another (0 and o, 1, l and i). Sixteen of them are about 79 bits.
const IDLetters = "23456789abcdefghjkmnpqrstuvwxyz"

// IDLength is the length of a new client's ID.
const IDLength = 16

// NewID is a random ID for a new client, none of taken.
func NewID(taken func(string) bool) (string, error) {
	limit := big.NewInt(int64(len(IDLetters)))
	for range 100 {
		var b strings.Builder
		for range IDLength {
			n, err := rand.Int(rand.Reader, limit)
			if err != nil {
				return "", err
			}
			b.WriteByte(IDLetters[n.Int64()])
		}
		if id := b.String(); !taken(id) {
			return id, nil
		}
	}
	return "", errors.New("no free ID was found")
}

// Named is a client record that carries a name.
type Named struct{ ID, Name string }

// Names are the clients with a name in their record, by ID. A record that cannot be read has none here; the
// diagnostics name it.
func Names(dir string) []Named {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Named
	for _, e := range entries {
		if !ValidID(e.Name()) {
			continue
		}
		if c, _, err := ReadClient(dir, e.Name()); err == nil && c.Name != "" {
			out = append(out, Named{e.Name(), c.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// SafeName is the form of a client's name a file of it is offered under: Latin letters, digits, - and _, at most 40
// characters. Anything else becomes "-", and a run of them one; "" when nothing is left.
func SafeName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-'
		if !ok || r == '-' {
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = true
			continue
		}
		b.WriteRune(r)
		dash = false
	}
	safe := strings.Trim(b.String(), "-")
	if len(safe) > 40 {
		safe = strings.TrimRight(safe[:40], "-")
	}
	return safe
}

// Offered is the name, without ".ovpn", a client's profile is offered to its user under (the owner's choice of
// 2026-12-01). A client without a name in its record, as every client before v1.1, keeps its ID, which is its name.
// One with a name gets SafeName of it, unless nothing is left, or another client has that name or ID in any
// letter case: then darban- and the first six characters of its ID.
func Offered(id, name string, others []string) string {
	if name == "" {
		return id
	}
	safe := SafeName(name)
	for _, other := range others {
		if strings.EqualFold(other, safe) {
			safe = ""
		}
	}
	if safe == "" {
		return "darban-" + id[:min(6, len(id))]
	}
	return safe
}

// offeredIn is Offered for a client of dir, with every other client of dir and every ID in ids as the others.
func offeredIn(dir, id string, ids []string) (string, error) {
	c, _, err := ReadClient(dir, id)
	if err != nil {
		return "", err
	}
	var others []string
	for _, other := range ids {
		if other != id {
			others = append(others, other)
		}
	}
	for _, n := range Names(dir) {
		if n.ID != id {
			others = append(others, n.ID, SafeName(n.Name))
		}
	}
	return Offered(id, c.Name, others), nil
}

// pkiIDs are the common names a PKI knows: those of its database (index.txt), valid, revoked or expired, and those of
// its issued folder. A new ID must be none of them.
func pkiIDs(pki string) []string {
	var ids []string
	if data, err := os.ReadFile(filepath.Join(pki, "index.txt")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if at := strings.LastIndex(line, "/CN="); at >= 0 {
				cn, _, _ := strings.Cut(line[at+len("/CN="):], "/")
				ids = append(ids, cn)
			}
		}
	}
	paths, _ := filepath.Glob(filepath.Join(pki, "issued", "*.crt"))
	for _, p := range paths {
		ids = append(ids, strings.TrimSuffix(filepath.Base(p), ".crt"))
	}
	return ids
}
