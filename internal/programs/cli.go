package programs

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/MohZeh/Darban-VPN/internal/identity"
	"github.com/MohZeh/Darban-VPN/internal/ledger"
	"github.com/MohZeh/Darban-VPN/internal/records"
)

// DefaultIdentity is the identity directory of a server; the programs are kept beside it.
const DefaultIdentity = "/var/lib/darban/identity.json"

// Usage is the part of darban-core's usage about programs.
const Usage = `
darban-core programs COMMAND [options] [--identity FILE]: the programs that use the machine interface, for root on this
server (docs/design/program-access.md). They are kept in programs.json beside FILE (` + DefaultIdentity + `).
  list                   prints "program ID KIND STATE SCOPES REACH MAX_USERS CREATED NAME" for each: KIND service or
                         console, STATE active or disabled, SCOPES as read,manage, REACH own, all or "-", MAX_USERS
                         the most active users a service may have or "-" for no cap
  get --id ID            prints that line for one
  add --name NAME --kind service|console --scopes SCOPE,... [--reach own|all] [--max-users N]
                         makes a program; prints its line, then "key KEY". The key is shown this once and is not kept
  set-access --id ID --scopes SCOPE,... [--reach own|all] [--max-users N]
                         all of it anew: without --max-users, or with 0, the service has no cap
  new-key --id ID        prints the line, then "key KEY": the old key is of no use at once
  disable --id ID
  enable --id ID
  remove --id ID         its users stay, as the server's own (darban-core users list --program ID)
SCOPE is read, manage, settings, network or admin. A service has a reach; a console has none, and has the scope read.
Disabling or removing a console, or giving it a new key, ends the sessions opened through it; when they could not be
ended the change holds, and the command says so and exits with status 1. A store that cannot be read is
"ERROR: damaged: PATH: REASON" with exit status 3, and is left as it was. A refusal is "REFUSED: REASON" with exit
status 4.
`

var errUsage = errors.New("usage")

// Run is darban-core programs. open is the store beside the identity directory at a path, with the sessions it ends
// (auth.Programs).
func Run(args []string, stdout, stderr io.Writer, open func(identityFile string) *Store) int {
	err := run(args, stdout, open)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprint(stderr, Usage)
		return 2
	// The change is saved, so this is no damage of the programs, whatever kept the sessions from ending.
	case errors.Is(err, ErrSessions):
	case errors.Is(err, ledger.ErrDamaged):
		fmt.Fprintf(stderr, "ERROR: %s\n", err)
		return 3
	case errors.Is(err, identity.ErrNotFound), errors.Is(err, identity.ErrInvalid), errors.Is(err, identity.ErrForbidden):
		fmt.Fprintf(stderr, "REFUSED: %s\n", err)
		return 4
	}
	fmt.Fprintf(stderr, "ERROR: %s\n", err)
	return 1
}

// options are the options of each command besides --identity: those it needs, then those it may have.
var options = map[string][2][]string{
	"list":       {nil, nil},
	"get":        {{"id"}, nil},
	"add":        {{"name", "kind", "scopes"}, {"reach", "max-users"}},
	"set-access": {{"id", "scopes"}, {"reach", "max-users"}},
	"new-key":    {{"id"}, nil},
	"disable":    {{"id"}, nil},
	"enable":     {{"id"}, nil},
	"remove":     {{"id"}, nil},
}

func run(args []string, stdout io.Writer, open func(string) *Store) error {
	if len(args) == 0 {
		return errUsage
	}
	takes, known := options[args[0]]
	if !known {
		return errUsage
	}
	flags := flag.NewFlagSet("programs", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	file := flags.String("identity", DefaultIdentity, "")
	values := map[string]*string{}
	for _, names := range takes {
		for _, name := range names {
			values[name] = flags.String(name, "", "")
		}
	}
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || *file == "" {
		return errUsage
	}
	for _, name := range takes[0] {
		if *values[name] == "" {
			return errUsage
		}
	}
	o := func(name string) string {
		if v := values[name]; v != nil {
			return *v
		}
		return ""
	}
	store, root := open(*file), identity.Request{Channel: identity.Root}
	w := records.NewWriter(stdout)
	line := func(p identity.Program) {
		state, reach := "active", string(p.Reach)
		if p.Disabled {
			state = "disabled"
		}
		if reach == "" {
			reach = "-"
		}
		var scopes []string
		for _, sc := range p.Scopes {
			scopes = append(scopes, string(sc))
		}
		most := "-"
		if p.MaxUsers > 0 {
			most = strconv.Itoa(p.MaxUsers)
		}
		w.Write("program", p.ID, string(p.Kind), state, strings.Join(scopes, ","), reach, most,
			strconv.FormatInt(p.Created, 10), p.Name)
	}
	var p identity.Program
	var key string
	var err error
	most := 0
	if text := o("max-users"); text != "" {
		if most, err = strconv.Atoi(text); err != nil {
			return fmt.Errorf("%w: --max-users is a whole number", identity.ErrInvalid)
		}
	}
	switch args[0] {
	case "list":
		list, err := store.List(root)
		if err != nil {
			return err
		}
		for _, p := range list {
			line(p)
		}
		return w.Flush()
	case "get":
		p, err = store.Get(root, o("id"))
	case "add":
		p, key, err = store.Add(root, New{Name: o("name"), Kind: identity.Kind(o("kind")), Scopes: scopesOf(o("scopes")),
			Reach: identity.Reach(o("reach")), MaxUsers: most})
	case "set-access":
		p, err = store.SetAccess(root, o("id"), scopesOf(o("scopes")), identity.Reach(o("reach")), most)
	case "new-key":
		p, key, err = store.NewKey(root, o("id"))
	case "disable":
		p, err = store.Disable(root, o("id"))
	case "enable":
		p, err = store.Enable(root, o("id"))
	case "remove":
		return store.Remove(root, o("id"))
	}
	// With ErrSessions the change is saved: the new key is given, or it would be lost.
	if err != nil && !errors.Is(err, ErrSessions) {
		return err
	}
	line(p)
	if key != "" {
		w.Write("key", key)
	}
	if werr := w.Flush(); werr != nil {
		return werr
	}
	return err
}

func scopesOf(text string) []identity.Scope {
	out := []identity.Scope{}
	for _, sc := range strings.Split(text, ",") {
		out = append(out, identity.Scope(sc))
	}
	return out
}
