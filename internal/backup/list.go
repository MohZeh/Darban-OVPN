package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Listed is one backup on the server, as the machine interface lists it.
type Listed struct {
	// ID names it: 16 hexadecimal digits made of the archive's name, which holds the server's name and is not given out.
	ID string
	// Name is the archive, in the folder of the backups.
	Name    string
	Created int64
	Size    int64
	// SHA256 is the archive's, as its manifest recorded it when it was made. Open says whether it still is.
	SHA256 string
}

// What Open refuses.
var (
	// ErrGone is a backup that is not there any more.
	ErrGone = errors.New("no such backup")
	// ErrChanged is a file that is not the backup its manifest, or who asked for it, knows.
	ErrChanged = errors.New("the backup was replaced or damaged since")
)

// ageHeader starts every file age has locked. Nothing else is ever handed out.
const ageHeader = "age-encryption.org/v1\n"

// List is every backup in dir that has a manifest, the newest first. One without a manifest that can be read is not
// listed: when it was made, and which bytes it had, are not known.
func List(dir string) ([]Listed, error) {
	files, err := listBackups(dir)
	if err != nil {
		return nil, err
	}
	out := []Listed{}
	for _, f := range files {
		m, err := readOuter(filepath.Join(dir, manifestOf(f.name)))
		if err != nil || !hexDigest.MatchString(m.ArchiveSHA256) {
			continue
		}
		created, err := time.Parse("2006-01-02T15:04:05Z", m.Created)
		if err != nil {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, f.name))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		sum := sha256.Sum256([]byte(f.name))
		out = append(out, Listed{ID: hex.EncodeToString(sum[:8]), Name: f.name, Created: created.Unix(), Size: info.Size(),
			SHA256: m.ArchiveSHA256})
	}
	return out, nil
}

// Open opens the archive name in dir for reading: a regular file, never a link, that age locked. The caller closes it.
func Open(dir, name string) (*os.File, fs.FileInfo, error) {
	if !archiveName.MatchString(name) {
		return nil, nil, ErrGone
	}
	path := filepath.Join(dir, name)
	named, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, ErrGone
	}
	if err != nil {
		return nil, nil, err
	}
	if !named.Mode().IsRegular() {
		return nil, nil, ErrChanged
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, ErrGone
	}
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	head := make([]byte, len(ageHeader))
	if err == nil {
		_, err = f.ReadAt(head, 0)
	}
	// The file opened is the one that was looked at, so a link put there in between is not followed.
	if err != nil && !errors.Is(err, io.EOF) || info == nil || !os.SameFile(named, info) || string(head) != ageHeader {
		f.Close()
		return nil, nil, ErrChanged
	}
	return f, info, nil
}

// Sum is the SHA-256 of an open file, as hexadecimal digits.
func Sum(f *os.File) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(f, 0, 1<<62)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
