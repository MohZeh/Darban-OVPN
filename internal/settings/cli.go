package settings

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

// Usage is the part of darban-core's usage about the settings.
const Usage = `
  darban-core config check --key KEY --value VALUE
  darban-core config check --file FILE|-
  darban-core config schema
config check judges a value of one setting, by its name in the interface or in /etc/darban/config, or a whole
settings file (- for standard input), against the one schema of the settings (internal/settings). It exits 0 when
all is allowed, and 1 when not: for a value it says why on standard error, for a file it prints each key it refuses,
one a line, in the order of the file; a key it does not know is not its to judge. It exits 2 when it cannot judge:
a file it cannot read, one too large or not lines, or a request it does not understand. config schema prints the schema,
one key a line: its name, its key in the file or -, its kind, its group, whether OpenVPN restarts and its scope.
`

var errUsage = errors.New("usage")

// Run is darban-core config.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	code, err := run(args, stdin, stdout, stderr)
	switch {
	case errors.Is(err, errUsage):
		fmt.Fprint(stderr, Usage)
		return 2
	case err != nil:
		fmt.Fprintf(stderr, "ERROR: %s\n", err)
		return 2
	}
	return code
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(args) == 0 {
		return 0, errUsage
	}
	switch args[0] {
	case "schema":
		if len(args) != 1 {
			return 0, errUsage
		}
		for _, k := range Keys {
			file := k.File
			if file == "" {
				file = "-"
			}
			fmt.Fprintf(stdout, "%s\t%s\t%s\t%d\t%t\t%s\n", k.Name, file, k.Kind, k.Group, k.Restart, k.Scope)
		}
		return 0, nil
	case "check":
	default:
		return 0, errUsage
	}
	flags := flag.NewFlagSet("config check", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	key := flags.String("key", "", "")
	value := flags.String("value", "", "")
	file := flags.String("file", "", "")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return 0, errUsage
	}
	valueSet := false
	flags.Visit(func(f *flag.Flag) { valueSet = valueSet || f.Name == "value" })
	switch {
	case *file != "" && *key == "" && !valueSet:
		r := stdin
		if *file != "-" {
			f, err := os.Open(*file)
			if err != nil {
				return 0, err
			}
			defer f.Close()
			r = f
		}
		pairs, err := Parse(r)
		if err != nil {
			return 0, err
		}
		bad := Bad(pairs)
		for _, k := range bad {
			fmt.Fprintln(stdout, k)
		}
		if len(bad) > 0 {
			return 1, nil
		}
		return 0, nil
	case *key != "" && *file == "" && valueSet:
		k, ok := Find(*key)
		if !ok {
			return 0, fmt.Errorf("no setting is named %q", *key)
		}
		if err := k.Check(*value); err != nil {
			fmt.Fprintf(stderr, "REFUSED: %s\n", err)
			return 1, nil
		}
		return 0, nil
	}
	return 0, errUsage
}
