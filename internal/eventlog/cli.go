package eventlog

import (
	"flag"
	"fmt"
	"io"

	"github.com/MohZeh/Darban-OVPN/internal/users"
)

// Usage is the part of darban-core's usage about eventlog.
const Usage = `
eventlog append --dir DIR --kind connected|disconnected|settings_rolled_back [--profile CN] [--users DIR] [--detail TEXT]
    writes one event to the log of events.since (internal/eventlog), with the next number, its node and its engine.
    With --users, the event names the user who holds the profile, when one does. Prints nothing; exit 1 on an error.
`

// Run is darban-core eventlog.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "append" {
		fmt.Fprint(stderr, Usage)
		return 2
	}
	flags := flag.NewFlagSet("eventlog", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "")
	kind := flags.String("kind", "", "")
	profile := flags.String("profile", "", "")
	usersDir := flags.String("users", "", "")
	detail := flags.String("detail", "", "")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() > 0 || *dir == "" || *kind == "" {
		fmt.Fprint(stderr, Usage)
		return 2
	}
	user := ""
	if *profile != "" && *usersDir != "" {
		// Who holds the profile, read as it is now; a profile no user holds, or a store not made, names none.
		if u, err := (&users.Store{Dir: *usersDir}).Holder(*profile); err == nil {
			user = u.ID
		}
	}
	if _, err := (&Log{Dir: *dir}).Append(*kind, user, *profile, *detail); err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return 1
	}
	return 0
}
