// Package backup is darban-core backup: the archives of the CA, what goes in them, how one is checked before anything
// is restored, and how server.conf is written again from the template of this tool's setup.
//
// Nothing here runs anything taken from an archive. Every member is read as data: its name must be one of the closed
// list, its bytes are checked for the kind of file that name says it is, and only then is it written, under that name,
// into an empty folder the caller gives. Nothing is written outside the paths given.
package backup

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strconv"
)

// Usage is the part of darban-core's usage about backups.
const Usage = `
darban-core backup COMMAND [options]: the archives of the CA (lib/darban/backup.sh, lib/darban/restore.sh).
  pack --out TAR --inner JSON --pki DIR --server DIR --config DIR --ledger DIR --host NAME --version V
       --server-id FILE --backups DIR
           writes the archive of the closed list and its inner manifest; prints content=<hash> and the facts the
           outer manifest needs. --server-id is this server's ID, made once when it is not there; --backups is the
           folder of the backups, whose manifests give the next sequence number.
  outer --inner JSON --archive FILE --encryption recipient|passphrase
           prints the manifest kept beside an encrypted archive
  check --archive TAR --stage DIR
           checks every member against the closed list and the manifest inside, and only then writes them into
           the empty folder DIR; prints key=value lines
  conf --conf FILE --server-dir DIR
           prints server.conf written again from the template, with only the allowed parameters of the old one;
           notes go to standard error
  value --manifest JSON --archive FILE --field NAME
           prints one value of an outer manifest, when the archive beside it still has the checksum it recorded
  prune --dir DIR --keep N [--made NAME]
           deletes all but the newest N backups by their sequence number; never the one just made, nor the one
           latest.tar.age names
A refusal is "REFUSED: <reason>" on standard error with exit status 2; value exits 1 when it has no value.
`

// Schema is the version of the manifest. A backup of another schema is never restored (C.16.4).
const Schema = 1

// The limits of an archive.
const (
	MaxMembers = 2000
	MaxFile    = 1024 * 1024
	MaxTotal   = 20 * 1024 * 1024
)

// Mark is the first line of a server.conf made by this tool's setup.
const Mark = "# Created by Darban OVPN server-setup."

const name = `[A-Za-z0-9][A-Za-z0-9._@+-]{0,127}`

// kind is what a member holds, so that its bytes are checked as that, and as nothing else.
type kind int

const (
	kindManifest kind = iota
	kindCert          // PEM certificates, each one parsed
	kindKey           // PEM private keys
	kindRequest       // PEM certificate requests
	kindCRL           // text; restore.sh says when it cannot be read and makes a new one
	kindIndex         // the CA database of OpenSSL: tab-separated rows
	kindAttr          // index.txt.attr: "key = value" lines
	kindSerial        // one hexadecimal number
	kindText          // server.conf and the tls-crypt key: text, read later by their own parsers
	kindSettings      // /etc/darban/config: KEY=value lines, never sourced
	kindDomain        // /etc/darban/domain: the server's address
	kindRecord        // a record of when a client was seen: key=value lines
)

type entry struct {
	pattern *regexp.Regexp
	kind    kind
}

// closed is the list of what an archive may hold. Anything else refuses the whole archive. G19a (the identity
// directory) and G23 (the credit ledger) add their files here, with the version they write into Stores.
var closed = func() []entry {
	list := []struct {
		pattern string
		kind    kind
	}{
		{`manifest\.json`, kindManifest},
		{`pki/ca\.crt`, kindCert},
		{`pki/private/ca\.key`, kindKey},
		{`pki/index\.txt`, kindIndex},
		{`pki/index\.txt\.attr`, kindAttr},
		{`pki/serial`, kindSerial},
		{`pki/crl\.pem`, kindCRL},
		{`pki/issued/` + name + `\.crt`, kindCert},
		{`pki/private/` + name + `\.key`, kindKey},
		{`pki/reqs/` + name + `\.req`, kindRequest},
		{`server/ca\.crt`, kindCert},
		{`server/server\.crt`, kindCert},
		{`server/server\.key`, kindKey},
		{`server/tls-crypt\.key`, kindText},
		{`server/crl\.pem`, kindCRL},
		{`server/server\.conf`, kindText},
		{`darban/config`, kindSettings},
		{`darban/domain`, kindDomain},
		{`clients/` + name, kindRecord},
	}
	out := make([]entry, len(list))
	for i, e := range list {
		out[i] = entry{regexp.MustCompile(`^` + e.pattern + `$`), e.kind}
	}
	return out
}()

// dirs are the folders an archive may name.
var dirs = map[string]bool{"pki": true, "pki/private": true, "pki/issued": true, "pki/reqs": true, "server": true,
	"darban": true, "clients": true}

// required are the members without which a backup restores no server.
var required = []string{"pki/ca.crt", "pki/private/ca.key", "pki/index.txt", "server/server.conf", "server/server.crt",
	"server/server.key", "server/tls-crypt.key"}

// memberKind is the kind of a member of the closed list, and false for a name not on it.
func memberKind(member string) (kind, bool) {
	for _, e := range closed {
		if e.pattern.MatchString(member) {
			return e.kind, true
		}
	}
	return 0, false
}

// Refused is the reason an archive, or a server.conf, is not restored, or a backup not made.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return r.Reason }

func refuse(format string, args ...any) error { return &Refused{fmt.Sprintf(format, args...)} }

var errUsage = errors.New("usage")

// errNoValue is value's answer when the manifest gives none: exit 1, nothing said.
var errNoValue = errors.New("no value")

// Run is darban-core backup.
func Run(args []string, stdout, stderr io.Writer) int {
	err := run(args, stdout, stderr)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprint(stderr, Usage)
		return 2
	case errors.Is(err, errNoValue):
		return 1
	}
	var refused *Refused
	if errors.As(err, &refused) {
		fmt.Fprintf(stderr, "REFUSED: %s\n", refused.Reason)
		return 2
	}
	fmt.Fprintf(stderr, "REFUSED: %s\n", err)
	return 2
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	command := args[0]
	flags := flag.NewFlagSet("backup "+command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	opt := map[string]*string{}
	str := func(names ...string) {
		for _, n := range names {
			opt[n] = flags.String(n, "", "")
		}
	}
	switch command {
	case "pack":
		str("out", "inner", "pki", "server", "config", "ledger", "host", "version", "server-id", "backups")
	case "outer":
		str("inner", "archive", "encryption")
	case "check":
		str("archive", "stage")
	case "conf":
		str("conf", "server-dir")
	case "value":
		str("manifest", "archive", "field")
	case "prune":
		str("dir", "keep")
		opt["made"] = flags.String("made", "", "")
	default:
		return errUsage
	}
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return errUsage
	}
	for n, v := range opt {
		if *v == "" && n != "made" {
			return errUsage
		}
	}
	o := func(n string) string { return *opt[n] }
	switch command {
	case "pack":
		return Pack(PackOptions{Out: o("out"), Inner: o("inner"), PKI: o("pki"), Server: o("server"),
			Config: o("config"), Ledger: o("ledger"), Host: o("host"), Version: o("version"),
			ServerIDFile: o("server-id"), Backups: o("backups")}, stdout)
	case "outer":
		if o("encryption") != "recipient" && o("encryption") != "passphrase" {
			return errUsage
		}
		return Outer(o("inner"), o("archive"), o("encryption"), stdout)
	case "check":
		return Check(o("archive"), o("stage"), stdout)
	case "conf":
		return Conf(o("conf"), o("server-dir"), stdout, stderr)
	case "value":
		return Value(o("manifest"), o("archive"), o("field"), stdout)
	default:
		keep, err := strconv.Atoi(o("keep"))
		if err != nil || keep < 1 {
			return errUsage
		}
		return Prune(o("dir"), keep, o("made"))
	}
}
