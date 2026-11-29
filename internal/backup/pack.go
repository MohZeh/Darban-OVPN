package backup

import (
	"archive/tar"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/MohZeh/Darban-OVPN/internal/strictjson"
)

// PackOptions are the folders a backup is made of, and where it goes.
type PackOptions struct {
	Out, Inner                  string
	PKI, Server, Config, Ledger string
	Host, Version               string
	ServerIDFile, Backups       string
	now                         func() time.Time
}

type source struct {
	member string
	data   []byte
	info   fs.FileInfo
}

// collect is the files of this server the closed list allows, sorted by their name in the archive. Each is read
// once, so its checksum is that of the bytes the archive holds.
func collect(o PackOptions) ([]source, error) {
	var found []source
	seen := map[string]bool{}
	add := func(member, path string) error {
		if _, ok := memberKind(member); !ok || seen[member] {
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		if info.Size() > MaxFile {
			return refuse("%s is larger than %d bytes", member, MaxFile)
		}
		data, err := readSmall(path)
		if err != nil {
			return err
		}
		seen[member] = true
		found = append(found, source{member, data, info})
		return nil
	}
	list := func(dir string) []string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		return names
	}
	var err error
	try := func(member, path string) {
		if err == nil {
			err = add(member, path)
		}
	}
	for _, n := range []string{"ca.crt", "index.txt", "index.txt.attr", "serial", "crl.pem"} {
		try("pki/"+n, filepath.Join(o.PKI, n))
	}
	try("pki/private/ca.key", filepath.Join(o.PKI, "private", "ca.key"))
	for _, f := range []struct{ folder, suffix string }{{"issued", ".crt"}, {"private", ".key"}, {"reqs", ".req"}} {
		for _, n := range list(filepath.Join(o.PKI, f.folder)) {
			if strings.HasSuffix(n, f.suffix) {
				try("pki/"+f.folder+"/"+n, filepath.Join(o.PKI, f.folder, n))
			}
		}
	}
	for _, n := range []string{"ca.crt", "server.crt", "server.key", "tls-crypt.key", "crl.pem", "server.conf"} {
		try("server/"+n, filepath.Join(o.Server, n))
	}
	for _, n := range []string{"config", "domain"} {
		try("darban/"+n, filepath.Join(o.Config, n))
	}
	for _, n := range list(o.Ledger) {
		try("clients/"+n, filepath.Join(o.Ledger, n))
	}
	if err != nil {
		return nil, err
	}
	sort.Slice(found, func(i, j int) bool { return found[i].member < found[j].member })
	return found, nil
}

// readSmall reads a file of at most MaxFile bytes.
func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFile {
		return nil, refuse("%s is larger than %d bytes", path, MaxFile)
	}
	return data, nil
}

// contentHash is the checksum of what a backup holds, without the manifest: equal for two backups of the same files.
func contentHash(members map[string]Member) string {
	names := make([]string, 0, len(members))
	for n := range members {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "%s %s\n", n, members[n].SHA256)
	}
	return sha256Hex([]byte(b.String()))
}

// Pack writes the archive and its inner manifest, and prints the facts the manager reads.
func Pack(o PackOptions, stdout io.Writer) error {
	if o.now == nil {
		o.now = time.Now
	}
	sources, err := collect(o)
	if err != nil {
		return err
	}
	byName := map[string]*source{}
	for i := range sources {
		byName[sources[i].member] = &sources[i]
	}
	for _, need := range required {
		if byName[need] == nil {
			return refuse("%s is missing on this server", need)
		}
	}
	fingerprint, err := caFingerprint(byName["pki/ca.crt"].data)
	if err != nil {
		return err
	}
	id, err := ServerID(o.ServerIDFile)
	if err != nil {
		return err
	}
	sequence, err := nextSequence(o.Backups)
	if err != nil {
		return err
	}
	members := map[string]Member{}
	for _, s := range sources {
		members[s.member] = Member{SHA256: sha256Hex(s.data), Size: int64(len(s.data))}
	}
	valid, revoked := indexCounts(byName["pki/index.txt"].data)
	now := o.now()
	inner := Inner{
		Schema: Schema, Tool: "darban-ovpn", Version: o.Version, Created: now.UTC().Format("2006-01-02T15:04:05Z"),
		Host: o.Host, CAFingerprint: fingerprint, Clients: Clients{Valid: valid, Revoked: revoked},
		Content: contentHash(members), Members: members, Sequence: sequence, ServerID: id, Stores: &Stores{},
	}
	data, err := encode(&inner, false)
	if err != nil {
		return err
	}
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	header := func(name string, size int64, mode fs.FileMode, mtime time.Time) *tar.Header {
		return &tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: int64(mode.Perm()),
			ModTime: mtime.Truncate(time.Second), Uname: "root", Gname: "root", Format: tar.FormatPAX}
	}
	if err := tw.WriteHeader(header("manifest.json", int64(len(data)), 0o600, now)); err != nil {
		return err
	}
	if _, err := tw.Write(data); err != nil {
		return err
	}
	for _, s := range sources {
		if err := tw.WriteHeader(header(s.member, int64(len(s.data)), s.info.Mode(), s.info.ModTime())); err != nil {
			return err
		}
		if _, err := tw.Write(s.data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := writeNew(o.Out, archive.Bytes()); err != nil {
		return err
	}
	if err := writeNew(o.Inner, data); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "content=%s\ncreated=%s\nca_fingerprint=%s\nvalid=%d\nrevoked=%d\nserver_id=%s\nsequence=%d\n",
		inner.Content, inner.Created, fingerprint, valid, revoked, id, sequence)
	return nil
}

// writeNew writes a file that is not there yet, readable by root only, and syncs it.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Outer prints the manifest kept beside an encrypted archive.
func Outer(innerPath, archive, encryption string, stdout io.Writer) error {
	f, err := os.Open(innerPath)
	if err != nil {
		return err
	}
	defer f.Close()
	var inner Inner
	if err := strictjson.Read(f, &inner); err != nil {
		return err
	}
	sum, err := sha256File(archive)
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(inner.Members))
	for n := range inner.Members {
		paths = append(paths, n)
	}
	sort.Strings(paths)
	outer := OuterManifest{
		Archive: filepath.Base(archive), ArchiveSHA256: sum, CAFingerprint: inner.CAFingerprint, Clients: inner.Clients,
		Content: inner.Content, Created: inner.Created, Encryption: encryption, Host: inner.Host, Paths: paths,
		Schema: inner.Schema, Sequence: inner.Sequence, ServerID: inner.ServerID, Stores: inner.Stores,
		Tool: inner.Tool, Version: inner.Version,
	}
	data, err := encode(&outer, true)
	if err != nil {
		return err
	}
	_, err = stdout.Write(data)
	return err
}

// ServerID is the ID of this server in the file at path, 32 hexadecimal digits. When the file is not there, it is
// made once: a random ID goes to a temporary file beside it, which is synced, then linked to its name, which fails
// when another writer made it first, so an ID is never replaced (H6). A file that is there but cannot be read, or
// holds no ID, is an error, never a reason to write a new one.
func ServerID(path string) (string, error) {
	for try := 0; try < 2; try++ {
		data, err := os.ReadFile(path)
		if err == nil {
			id := strings.TrimSpace(string(data))
			if !serverID.MatchString(id) {
				return "", refuse("%s does not hold a server ID; look at it by hand", path)
			}
			return id, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", refuse("the server ID cannot be read: %v", err)
		}
		if err := makeServerID(path); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", refuse("the server ID cannot be written: %v", err)
		}
	}
	return "", refuse("the server ID cannot be read")
}

func makeServerID(path string) error {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".server-id.*")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if _, err := temp.WriteString(hex.EncodeToString(raw) + "\n"); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Link(name, path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// nextSequence is one more than the highest sequence of the backups in dir. A manifest that cannot be read, or one of
// v1.0, which has none, counts as 0.
func nextSequence(dir string) (uint64, error) {
	backups, err := listBackups(dir)
	if err != nil {
		return 0, err
	}
	var high uint64
	for _, b := range backups {
		high = max(high, b.sequence)
	}
	return high + 1, nil
}
