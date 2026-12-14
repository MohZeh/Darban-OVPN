package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohZeh/Darban-OVPN/internal/users"
)

// creditFile is the agents' credit of one agent: a cap, a plan's cost, and a payment sales credited.
const creditFile = `{"format":1,"agents":[{"agent":"0123456789abcdef0123456789abcdef","cap":5,"plans":[],"version":1}],` +
	`"costs":[{"plan":"3e7b1d9f2a4c46e8b0d5f3a7c9e1b240","units":10}],"entries":[{"id":"f0e1d2c3b4a5469788796a5b4c3d2e1f",` +
	`"time":1800000000,"agent":"0123456789abcdef0123456789abcdef","kind":"added","units":40,"by":"sales","order":"order-1"}]}` + "\n"

// G23: the credit ledger is a member of the closed list, darban/credit, recorded in the manifest's stores, and comes
// out of a check as it went in. One that is not valid, or that the manifest does not name, refuses the archive.
func TestTheCreditRoundTrips(t *testing.T) {
	o := fakeServer(t)
	o.Credit = filepath.Join(filepath.Dir(o.Identity), "credit.json")
	write(t, o.Credit, creditFile)
	good, inner, _ := packed(t, o)
	var m Inner
	if err := readManifest(inner, &m); err != nil || m.Stores == nil || m.Stores.Credit != users.CreditFormat {
		t.Fatalf("the manifest's stores: %+v, %v", m.Stores, err)
	}
	if _, ok := m.Members["darban/credit"]; !ok {
		t.Fatalf("no member darban/credit: %v", m.Members)
	}
	_, stage, err := check(t, good)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(stage, "darban", "credit")); err != nil || string(got) != creditFile {
		t.Errorf("the credit in the stage: %q, %v", got, err)
	}
	without := changed(t, good, false, func(ms []tarMember) []tarMember {
		var out []tarMember
		for _, m := range ms {
			if m.hdr.Name != "darban/credit" {
				out = append(out, m)
			}
		}
		return out
	})
	if _, _, err := check(t, without); err == nil || !strings.Contains(err.Error(), "do not agree on the agents' credit") {
		t.Errorf("a manifest naming credit the archive lacks: %v", err)
	}
	for name, change := range map[string]func(string) string{
		"an unknown key":     func(s string) string { return strings.Replace(s, `"format":1`, `"format":1,"x":1`, 1) },
		"an order of no one": func(s string) string { return strings.Replace(s, `"by":"sales"`, `"by":"root"`, 1) },
		"another format":     func(s string) string { return strings.Replace(s, `"format":1`, `"format":2`, 1) },
	} {
		damaged := changed(t, good, false, func(ms []tarMember) []tarMember {
			for i := range ms {
				if ms[i].hdr.Name == "darban/credit" {
					ms[i].data = []byte(change(string(ms[i].data)))
				}
			}
			return ms
		})
		if _, _, err := check(t, damaged); err == nil || !strings.Contains(err.Error(), "darban/credit is not valid data") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A server without credit makes a backup without it, which says so.
	if err := os.Remove(o.Credit); err != nil {
		t.Fatal(err)
	}
	archive, inner, _ := packed(t, o)
	if _, _, err := check(t, archive); err != nil {
		t.Fatalf("a backup without credit: %v", err)
	}
	if err := readManifest(inner, &m); err != nil || m.Stores == nil || m.Stores.Credit != 0 {
		t.Errorf("its manifest: %+v, %v", m.Stores, err)
	}
}
