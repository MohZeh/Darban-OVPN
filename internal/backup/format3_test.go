package backup

import (
	"archive/tar"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// format3 is a backup as a build of data format 3 made it: the one given, with the member darban/credit, named in the
// manifest with its checksum, and with the version of its store.
func format3(t *testing.T, good string) string {
	t.Helper()
	credit := []byte(`{"format":1,"agents":[],"costs":[],"entries":[]}` + "\n")
	members := readTar(t, good)
	s := strings.Replace(string(members[0].data), `"identity": 1`, `"credit": 1, "identity": 1`, 1)
	s = strings.Replace(s, `"members": {`, fmt.Sprintf(`"members": {"darban/credit": {"sha256": %q, "size": %d},`, sha256Hex(credit), len(credit)), 1)
	if strings.Count(s, "credit") != 2 {
		t.Fatal("the manifest has no stores or no members to add to")
	}
	members[0].data = []byte(s)
	members = append(members, tarMember{&tar.Header{Name: "darban/credit", Typeflag: tar.TypeReg, Mode: 0o600}, credit})
	out := filepath.Join(t.TempDir(), "format3.tar")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(f)
	for _, m := range members {
		m.hdr.Size = int64(len(m.data))
		if err := tw.WriteHeader(m.hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(m.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	return out
}

// #227: data format 3 was only ever written by builds between two releases. A backup of it is refused as a whole before
// anything is written into the stage: its member is in no closed list. The version of its store, alone in a manifest,
// is an unknown key (TestCheckRefusesManifests).
func TestABackupOfFormat3IsRefused(t *testing.T) {
	o := fakeServer(t)
	good, _, _ := packed(t, o)
	if _, _, err := check(t, good); err != nil {
		t.Fatalf("the backup it is made of: %v", err)
	}
	onlyMember := changed(t, good, false, func(ms []tarMember) []tarMember {
		return append(ms, tarMember{&tar.Header{Name: "darban/credit", Typeflag: tar.TypeReg, Mode: 0o600, Size: 2}, []byte("{}")})
	})
	for name, archive := range map[string]string{"as it was made": format3(t, good), "the member alone": onlyMember} {
		_, stage, err := check(t, archive)
		if err == nil || !strings.Contains(err.Error(), "darban/credit") {
			t.Errorf("%s: %v, want the member refused by its name", name, err)
		}
		if left, err := os.ReadDir(stage); err == nil && len(left) != 0 {
			t.Errorf("%s: the refused backup left %v in the stage", name, left)
		}
	}
}
