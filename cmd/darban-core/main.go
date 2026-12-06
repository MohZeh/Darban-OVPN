// Command darban-core is the part of Darban OVPN written in Go. The manager in Bash runs it; it reads its options
// from the command line only, never from the environment, and writes records for Bash on standard output
// (internal/records). Errors go to standard error as "ERROR: ...", with exit status 1; a usage error exits with 2.
//
//	darban-core version
//	darban-core index --pki DIR --view list|table|stats|pending|crl [options]
//	darban-core index --pki DIR --view serials -- SERIAL...
//	darban-core json < RECORDS
//	darban-core geo fetch|merge|entry|routes|names|abroad|name|rpz [options]
//	darban-core linkd --dir DIR --cert FILE --key FILE --host HOST --port N [options]
//	darban-core backup pack|outer|check|conf|value|prune [options]
//	darban-core ledger client|events|share ... [options]
//	darban-core ca id|list|check [options]
//	darban-core cert info|crl [options]
//	darban-core persons list|add-owner|reset-password|reset-2fa [options]
//	darban-core users migrate|list|get|create|rename|set-*|profile-*|plan-* [options]
//	darban-core auth login|setup|session|logout|sessions|...|bans|unban --dir DIR [options] < JSON
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MohZeh/Darban-OVPN/internal/auth"
	"github.com/MohZeh/Darban-OVPN/internal/backup"
	"github.com/MohZeh/Darban-OVPN/internal/buildinfo"
	"github.com/MohZeh/Darban-OVPN/internal/cafile"
	"github.com/MohZeh/Darban-OVPN/internal/caindex"
	"github.com/MohZeh/Darban-OVPN/internal/certcheck"
	"github.com/MohZeh/Darban-OVPN/internal/geo"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/ledger"
	"github.com/MohZeh/Darban-OVPN/internal/linkd"
	"github.com/MohZeh/Darban-OVPN/internal/mgmt"
	"github.com/MohZeh/Darban-OVPN/internal/records"
	"github.com/MohZeh/Darban-OVPN/internal/users"
)

const usage = `Usage:
  darban-core version
  darban-core index --pki DIR --view VIEW [options]
  darban-core index --pki DIR --view serials -- SERIAL...
  darban-core json < RECORDS
  darban-core geo COMMAND [options]
  darban-core linkd [options]
  darban-core mgmt COMMAND [options]
  darban-core backup COMMAND [options]
  darban-core ledger COMMAND [options]
  darban-core ca COMMAND [options]
  darban-core cert COMMAND [options]
  darban-core persons COMMAND [options]
  darban-core users COMMAND [options]
  darban-core auth VERB --dir DIR [options] < JSON

Views of the CA database (index.txt), its certificates and the CRL, as records for the manager:
  list     the rows of "darban list", and why a valid certificate cannot be revoked here
  table    the table of "darban list", laid out, and the check of the CA key it needs
  stats    the number of valid, revoked, expired and soon expiring clients
  pending  revoked clients the CRL does not list yet
  crl      whether the CRL and the database agree (exit 1 and the reason when not)
  serials  the state of each certificate named by its serial, by its place among them

Options:
  --now EPOCH            the time to judge expiry by; default: now
  --server-serial HEX    the certificate OpenVPN serves, which is never listed
  --all                  list: the revoked clients too
  --ledger DIR           list: the records of when each client was seen
  --pending              list: the records of pending too, none when its CRL cannot be read
  --warn-days N          stats: a client expiring within N days counts as soon (default 30)
  --crl FILE             pending, crl, list with --pending: a CRL whose signature was verified
  --profiles DIR         table: the folder of the profiles kept on the server
  --online FILE          table: the clients connected now, one a line; - is standard input
  --management FILE      table: the clients connected now, asked of the management interface of this server.conf
  --events               table: the server records connection events
  --bytes                table: the terminal's locale is not UTF-8, so a name is counted in bytes
  --style NAME=VALUE     table: a colour or symbol of lib/ui.sh, by its name there; may be repeated
  --ca-key FILE          table: first a record of whether this key is the one of --ca-cert, "cakey ok" or
  --ca-cert FILE                "cakey unknown" when openssl must tell

json turns the records of an action (lib/darban/core.sh, record) on standard input into a JSON array, one object a
record. A record of a kind it does not know, or with the wrong number of fields, fails it, and nothing is written.
` + geo.Usage + linkd.Usage + mgmt.Usage + backup.Usage + ledger.Usage + cafile.Usage + certcheck.Usage + identity.Usage + users.Usage + auth.Usage

// stdin is where --online -, json, ledger events, a certificate for cert info and a password for persons read.
var stdin io.Reader = os.Stdin

// errUsage is a mistake in the command line.
var errUsage = errors.New("usage")

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "version", "--version":
		if len(args) != 1 {
			err = errUsage
			break
		}
		fmt.Fprintln(stdout, buildinfo.Version)
		return 0
	case "index":
		err = index(args[1:], stdout)
	case "json":
		if len(args) != 1 {
			err = errUsage
			break
		}
		err = records.JSON(stdin, stdout)
	case "geo":
		return geo.Run(args[1:], stdout, stderr)
	case "linkd":
		return linkd.Run(args[1:], stdout, stderr)
	case "mgmt":
		return mgmt.Run(args[1:], stdout, stderr)
	case "backup":
		return backup.Run(args[1:], stdout, stderr)
	case "ledger":
		return ledger.Run(args[1:], stdin, stdout, stderr)
	case "ca":
		return cafile.Run(args[1:], stdout, stderr)
	case "cert":
		return certcheck.Run(args[1:], stdin, stdout, stderr)
	case "persons":
		return identity.Run(args[1:], stdin, stdout, stderr, backup.ServerID, auth.SessionsFor)
	case "auth":
		return auth.Run(args[1:], stdin, stdout, stderr)
	case "users":
		return users.Run(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		err = errUsage
	}
	if errors.Is(err, errUsage) {
		fmt.Fprint(stderr, usage)
		return 2
	}
	if errors.Is(err, errSilent) {
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "ERROR: %s\n", err)
		return 1
	}
	return 0
}

func index(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("index", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var o caindex.Options
	var view, now, online, management, caKey, caCert string
	var t caindex.TableOptions
	style := styleFlag{}
	flags.StringVar(&o.PKI, "pki", "", "")
	flags.StringVar(&view, "view", "", "")
	flags.StringVar(&now, "now", "", "")
	flags.StringVar(&o.ServerSerial, "server-serial", "", "")
	flags.BoolVar(&o.All, "all", false, "")
	flags.StringVar(&o.Ledger, "ledger", "", "")
	flags.Int64Var(&o.WarnDays, "warn-days", 30, "")
	flags.StringVar(&o.CRL, "crl", "", "")
	flags.BoolVar(&o.Pending, "pending", false, "")
	flags.StringVar(&t.Profiles, "profiles", "", "")
	flags.StringVar(&online, "online", "", "")
	flags.StringVar(&management, "management", "", "")
	flags.BoolVar(&t.Events, "events", false, "")
	flags.BoolVar(&t.Bytes, "bytes", false, "")
	flags.Var(style, "style", "")
	flags.StringVar(&caKey, "ca-key", "", "")
	flags.StringVar(&caCert, "ca-cert", "", "")
	if err := flags.Parse(args); err != nil || o.PKI == "" || o.WarnDays < 0 {
		return errUsage
	}
	// Only serials takes arguments: the serials, after "--". It may be given none.
	if view != "serials" && flags.NArg() != 0 {
		return errUsage
	}
	o.Now = time.Now().Unix()
	if now != "" {
		value, err := strconv.ParseInt(now, 10, 64)
		if err != nil {
			return errUsage
		}
		o.Now = value
	}
	// Every argument is checked before the PKI is read: a mistake in the command line is a usage error, whatever is
	// on the disk.
	switch view {
	case "list", "stats", "pending", "serials":
	case "table":
		if (caKey == "") != (caCert == "") {
			return errUsage
		}
	case "crl":
		if o.CRL == "" {
			return errUsage
		}
	default:
		return errUsage
	}
	t.Style = style
	if view == "table" && management != "" && online == "" {
		// The same answer as --online, asked of the management interface here (lock and deadline of internal/mgmt):
		// when it cannot answer, nobody is online, as with an empty list.
		t.Online = map[string]bool{}
		if reply, err := mgmt.Exchange(mgmt.FromConf(management), "status 3", 10*time.Second); err == nil {
			t.Online = mgmt.Names(reply)
		}
	} else if view == "table" && online != "" {
		names, err := onlineNames(online)
		if err != nil {
			return err
		}
		t.Online = names
	}
	idx, err := caindex.Read(o.PKI)
	if err != nil {
		return err
	}
	w := records.NewWriter(stdout)
	switch view {
	case "list":
		caindex.List(w, idx, o)
	case "table":
		if caKey != "" {
			state := "unknown"
			if caindex.CAKeyMatches(caKey, caCert) {
				state = "ok"
			}
			w.Write("cakey", state)
		}
		caindex.Table(w, idx, o, t)
	case "stats":
		caindex.Stats(w, idx, o)
	case "serials":
		caindex.Serials(w, idx, flags.Args())
	case "pending":
		// As before, a CRL that cannot be read is said by the exit status alone: every caller has its own words.
		if err := caindex.Pending(w, idx, o); err != nil {
			return errSilent
		}
	case "crl":
		return caindex.CheckCRL(idx, o)
	default:
		return errUsage
	}
	return w.Flush()
}

// styleFlag is --style NAME=VALUE: a colour or symbol of lib/ui.sh. A name the table does not use is a usage
// error; one not given is empty, as lib/ui.sh leaves a colour on a terminal without them.
type styleFlag map[string]string

func (s styleFlag) String() string { return "" }

func (s styleFlag) Set(value string) error {
	name, text, found := strings.Cut(value, "=")
	if !found || !slices.Contains(caindex.StyleKeys, name) || strings.ContainsAny(text, "\t\n\x00") {
		return errUsage
	}
	s[name] = text
	return nil
}

// onlineNames reads the names of --online, one a line; an empty line names no one.
func onlineNames(path string) (map[string]bool, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(io.LimitReader(stdin, caindex.MaxPEMSize))
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		if line != "" {
			names[line] = true
		}
	}
	return names, nil
}

// errSilent fails without a message.
var errSilent = silentError{}

type silentError struct{}

func (silentError) Error() string { return "" }
