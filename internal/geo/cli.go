package geo

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"
)

// Usage is the part of the help of darban-core that is about the lists.
const Usage = `
Lists of blocked destinations (what lib/geolist.py was), from a source folder given as a URL ending in /:
  geo fetch --source URL --country CC --out FILE
  geo merge --out FILE [--list FILE]... [--extra "RANGE..."]
  geo entry ADDRESS_OR_RANGE
  geo routes --list FILE... --out FILE --android yes|no --budget BYTES
  geo names --source URL --file NAME... --out FILE
  geo abroad --source URL --file NAME --ranges FILE --server IP [--port N] [--threads N] --out FILE
  geo name NAME
  geo rpz [--list FILE]... [--block "NAME..."] [--allow "NAME..."] --out FILE
A list is replaced in one step, and only when the new one passes every check. A list that is refused exits with 2
and says why, alone, on standard error.
`

var errUsage = errors.New("usage")

type listFlag []string

func (l *listFlag) String() string     { return "" }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

// Run runs one command of "darban-core geo" and returns the exit status: 0 for success, 1 for an error, 2 for a
// list or an entry that is refused, for which the reason alone goes to standard error, and for a usage error.
func Run(args []string, stdout, stderr io.Writer) int {
	err := run(args, stdout, stderr)
	var refused *Refused
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprint(stderr, "Usage:"+Usage)
		return 2
	case errors.As(err, &refused):
		fmt.Fprintln(stderr, refused.Reason)
		return 2
	default:
		fmt.Fprintf(stderr, "ERROR: %s\n", err)
		return 1
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var source, country, out, extra, android, file, ranges, server, block, allow string
	budget := -1
	port, threads := 53, 8
	var lists, files listFlag
	switch args[0] {
	case "fetch":
		flags.StringVar(&source, "source", "", "")
		flags.StringVar(&country, "country", "", "")
		flags.StringVar(&out, "out", "", "")
	case "merge":
		flags.StringVar(&out, "out", "", "")
		flags.Var(&lists, "list", "")
		flags.StringVar(&extra, "extra", "", "")
	case "routes":
		flags.Var(&lists, "list", "")
		flags.StringVar(&out, "out", "", "")
		flags.StringVar(&android, "android", "", "")
		flags.IntVar(&budget, "budget", -1, "")
	case "names":
		flags.StringVar(&source, "source", "", "")
		flags.Var(&files, "file", "")
		flags.StringVar(&out, "out", "", "")
	case "abroad":
		flags.StringVar(&source, "source", "", "")
		flags.StringVar(&file, "file", "", "")
		flags.StringVar(&ranges, "ranges", "", "")
		flags.StringVar(&server, "server", "", "")
		flags.IntVar(&port, "port", 53, "")
		flags.IntVar(&threads, "threads", 8, "")
		flags.StringVar(&out, "out", "", "")
	case "rpz":
		flags.Var(&lists, "list", "")
		flags.StringVar(&block, "block", "", "")
		flags.StringVar(&allow, "allow", "", "")
		flags.StringVar(&out, "out", "", "")
	case "entry", "name":
	default:
		return errUsage
	}
	if err := flags.Parse(args[1:]); err != nil {
		return errUsage
	}
	rest := flags.Args()
	switch args[0] {
	case "entry", "name":
		if len(rest) != 1 {
			return errUsage
		}
	default:
		if len(rest) != 0 {
			return errUsage
		}
	}
	switch args[0] {
	case "fetch":
		if source == "" || country == "" || out == "" {
			return errUsage
		}
		return Fetch(FetchOptions{Source: source, Country: country, Out: out}, stdout, stderr)
	case "merge":
		if out == "" {
			return errUsage
		}
		return Merge(MergeOptions{Out: out, Lists: lists, Extra: extra}, stdout)
	case "entry":
		n, err := Entry(rest[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, n)
		return nil
	case "routes":
		if len(lists) == 0 || out == "" || (android != "yes" && android != "no") || budget < 0 {
			return errUsage
		}
		return Routes(RoutesOptions{Lists: lists, Out: out, Android: android, Budget: budget}, stdout)
	case "names":
		if source == "" || len(files) == 0 || out == "" {
			return errUsage
		}
		return Names(NamesOptions{Source: source, Files: files, Out: out}, stdout)
	case "abroad":
		if source == "" || file == "" || ranges == "" || server == "" || out == "" || port < 1 || port > 65535 || threads < 1 {
			return errUsage
		}
		return Abroad(AbroadOptions{Source: source, File: file, Ranges: ranges, Server: server,
			Port: strconv.Itoa(port), Threads: threads, Out: out}, stdout)
	case "name":
		clean, err := NameEntry(rest[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, clean)
		return nil
	case "rpz":
		if out == "" {
			return errUsage
		}
		return RPZ(RPZOptions{Lists: lists, Block: block, Allow: allow, Out: out, Now: time.Now()}, stdout)
	}
	return errUsage
}
