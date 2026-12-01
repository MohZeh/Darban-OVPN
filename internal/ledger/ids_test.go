package ledger

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestANewIDIsRandomWithoutLookAlikesAndFree(t *testing.T) {
	form := regexp.MustCompile(`^[23456789abcdefghjkmnpqrstuvwxyz]{16}$`)
	seen := map[string]bool{}
	for range 200 {
		id, err := NewID(func(string) bool { return false })
		if err != nil || !form.MatchString(id) || !ValidID(id) || seen[id] {
			t.Fatalf("%q %v", id, err)
		}
		seen[id] = true
	}
	calls := 0
	id, err := NewID(func(string) bool { calls++; return calls < 3 })
	if err != nil || calls != 3 || id == "" {
		t.Fatalf("a taken ID is not given: %q %d %v", id, calls, err)
	}
	if _, err := NewID(func(string) bool { return true }); err == nil {
		t.Fatal("an ID was given although every one was taken")
	}
}

func TestNewIDAvoidsTheRecordsAndThePKI(t *testing.T) {
	dir, pki := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(pki, "issued"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeText(t, filepath.Join(pki, "index.txt"), "V\t351231000000Z\t\t01\tunknown\t/CN=alice\nR\t351231000000Z\t250101000000Z\t02\tunknown\t/CN=bob\n")
	writeText(t, filepath.Join(pki, "issued", "carol.crt"), "x")
	got := map[string]bool{}
	for _, id := range pkiIDs(pki) {
		got[id] = true
	}
	if !got["alice"] || !got["bob"] || !got["carol"] {
		t.Fatalf("%v", got)
	}
	rc, out, _ := call(t, "", "client", "new-id", "--dir", dir, "--pki", pki)
	if rc != 0 || len(strings.TrimSpace(out)) != 16 {
		t.Fatalf("%d %q", rc, out)
	}
}

func TestSafeNameAndTheOfferedName(t *testing.T) {
	for name, want := range map[string]string{
		"ali-phone":                    "ali-phone",
		"Ali's phone":                  "Ali-s-phone",
		"  laptop  2 ":                 "laptop-2",
		"علی":                          "",
		"گوشی Ali":                     "Ali",
		"a--b__c":                      "a-b__c",
		strings.Repeat("x", 39) + " y": strings.Repeat("x", 39),
		strings.Repeat("ab", 30):       strings.Repeat("ab", 20),
	} {
		if got := SafeName(name); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", name, got, want)
		}
	}
	const id = "k7m2qx9tpr4vw8nz"
	for _, c := range []struct{ name, want string }{
		{"", id},                            // a client made before v1.1: its ID is its name
		{"ali-phone", "ali-phone"},          // a name in Latin letters
		{"علی", "darban-k7m2qx"},            // nothing left
		{"Bob", "darban-k7m2qx"},            // the name of an older client, in another letter case
		{"carol's laptop", "darban-k7m2qx"}, // the name another new client is offered under
	} {
		if got := Offered(id, c.name, []string{"bob", "carol-s-laptop"}); got != c.want {
			t.Errorf("Offered(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFindNamesAndOffer(t *testing.T) {
	dir, pki := t.TempDir(), t.TempDir()
	writeText(t, filepath.Join(pki, "index.txt"), "V\t351231000000Z\t\t01\tunknown\t/CN=bob\n")
	for id, name := range map[string]string{newID: "علی", "m3n4p5q6r7s8t9u2": "bob", "a2b3c4d5e6f7g8h9": "laptop"} {
		if err := SetClient(dir, id, "", name); err != nil {
			t.Fatal(err)
		}
	}
	writeText(t, filepath.Join(dir, oldID), "first_seen=1700000000000001\nlast_seen=1700000000000001\n")
	if rc, out, _ := call(t, "", "client", "find", "--dir", dir, "--name", "علی"); rc != 0 || out != "id\t"+newID+"\n" {
		t.Fatalf("find: %d %q", rc, out)
	}
	if rc, out, _ := call(t, "", "client", "find", "--dir", dir, "--name", "nobody"); rc != 0 || out != "" {
		t.Fatalf("find none: %d %q", rc, out)
	}
	if rc, out, _ := call(t, "", "client", "names", "--dir", dir); rc != 0 || strings.Count(out, "\n") != 3 || !strings.Contains(out, "name\t"+newID+"\tعلی\n") {
		t.Fatalf("names: %d %q", rc, out)
	}
	for id, want := range map[string]string{newID: "darban-K7m2Qx", "m3n4p5q6r7s8t9u2": "darban-m3n4p5", "a2b3c4d5e6f7g8h9": "laptop", oldID: oldID} {
		if rc, out, errText := call(t, "", "client", "offer", "--dir", dir, "--pki", pki, "--id", id); rc != 0 || out != want+"\n" {
			t.Errorf("offer %s: %d %q %q, want %q", id, rc, out, errText, want)
		}
	}
	for name, ok := range map[string]bool{"علی": true, "Ali's phone": true, " x": false, "x\ty": false, "": false, strings.Repeat("ی", 64): true} {
		rc, _, _ := call(t, "", "client", "name-ok", "--name", name)
		if (rc == 0) != ok {
			t.Errorf("name-ok %q: %d", name, rc)
		}
	}
}
