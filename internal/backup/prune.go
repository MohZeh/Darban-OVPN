package backup

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var archiveName = regexp.MustCompile(`^darban-pki-[A-Za-z0-9.-]+\.tar\.age$`)

type backupFile struct {
	name     string
	sequence uint64
	mtime    int64
}

// listBackups is every archive in dir, as a regular file, with the sequence its manifest records: 0 for a manifest
// of v1.0, which has none, or one that cannot be read.
func listBackups(dir string) ([]backupFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []backupFile
	for _, e := range entries {
		if !archiveName.MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		b := backupFile{name: e.Name(), mtime: info.ModTime().UnixNano()}
		if m, err := readOuter(filepath.Join(dir, manifestOf(e.Name()))); err == nil {
			b.sequence = m.Sequence
		}
		out = append(out, b)
	}
	// The newest first: by sequence, which no clock decides; the modification time and then the name only order
	// backups of v1.0 among themselves, and before every newer one.
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.sequence != b.sequence {
			return a.sequence > b.sequence
		}
		if a.mtime != b.mtime {
			return a.mtime > b.mtime
		}
		return a.name > b.name
	})
	return out, nil
}

func manifestOf(archive string) string {
	return strings.TrimSuffix(archive, ".tar.age") + ".manifest.json"
}

// Prune deletes all but the newest keep backups in dir, each with its manifest. The backup just made (made, a name
// in dir) and the one latest.tar.age names are never deleted, whatever their place (F-M09): a clock set back gives
// the newest an older time, never a lower sequence.
func Prune(dir string, keep int, made string) error {
	backups, err := listBackups(dir)
	if err != nil {
		return err
	}
	latest, _ := os.Readlink(filepath.Join(dir, "latest.tar.age"))
	var failed []string
	for i, b := range backups {
		if i < keep || b.name == made || b.name == latest {
			continue
		}
		for _, name := range []string{b.name, manifestOf(b.name)} {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				failed = append(failed, name)
			}
		}
	}
	if len(failed) != 0 {
		return fmt.Errorf("could not delete %s", strings.Join(failed, ", "))
	}
	return nil
}

// Value prints one value of the outer manifest at path, when the archive beside it still has the bytes it recorded.
// That is not proof the archive opens, which needs the private key, only that it is the one made.
func Value(path, archive, field string, stdout io.Writer) error {
	m, err := readOuter(path)
	if err != nil {
		return errNoValue
	}
	sum, err := sha256File(archive)
	if err != nil || sum != m.ArchiveSHA256 {
		return errNoValue
	}
	values := map[string]string{
		"archive": m.Archive, "archive_sha256": m.ArchiveSHA256, "ca_fingerprint": m.CAFingerprint,
		"content": m.Content, "created": m.Created, "encryption": m.Encryption, "host": m.Host,
		"recipient": m.Recipient, "schema": strconv.Itoa(m.Schema), "sequence": strconv.FormatUint(m.Sequence, 10), "server_id": m.ServerID,
		"tool": m.Tool, "version": m.Version,
	}
	value, known := values[field]
	if !known {
		return errUsage
	}
	_, err = fmt.Fprintln(stdout, value)
	return err
}
