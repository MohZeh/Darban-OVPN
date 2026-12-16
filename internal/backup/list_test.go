package backup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenGivesOnlyWhatAgeLocked(t *testing.T) {
	dir := t.TempDir()
	put := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("darban-pki-good.tar.age", ageHeader+"-> X25519 x\n")
	put("darban-pki-plain.tar.age", "a tar that nobody locked, longer than the header\n")
	put("darban-pki-short.tar.age", "age")
	put("secret", ageHeader)
	if err := os.Mkdir(filepath.Join(dir, "darban-pki-folder.tar.age"), 0o700); err != nil {
		t.Fatal(err)
	}
	f, info, err := Open(dir, "darban-pki-good.tar.age")
	if err != nil || info.Size() != int64(len(ageHeader)+12) {
		t.Fatalf("a locked backup: %v", err)
	}
	if sum, err := Sum(f); err != nil || sum != sha256Hex([]byte(ageHeader+"-> X25519 x\n")) {
		t.Errorf("its checksum: %s, %v", sum, err)
	}
	f.Close()
	for name, want := range map[string]error{"darban-pki-plain.tar.age": ErrChanged, "darban-pki-short.tar.age": ErrChanged,
		"darban-pki-folder.tar.age": ErrChanged, "darban-pki-none.tar.age": ErrGone, "secret": ErrGone,
		"../secret": ErrGone, "darban-pki-a/../../secret.tar.age": ErrGone, "": ErrGone} {
		if f, _, err := Open(dir, name); !errors.Is(err, want) || f != nil {
			t.Errorf("%q: %v, want %v", name, err, want)
		}
	}
	if list, err := List(filepath.Join(dir, "none")); err != nil || len(list) != 0 {
		t.Errorf("no folder: %v, %v", list, err)
	}
}
