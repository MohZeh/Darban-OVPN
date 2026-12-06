package mgmt

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Usage is the part of darban-core's usage about mgmt.
const Usage = `
mgmt talks to OpenVPN's management interface, taken from the one "management" line of server.conf (a unix socket,
or TCP on localhost). It holds a lock beside server.conf, so two callers never mix their replies. The exit status
says what happened: 0 done, 1 failed, 2 no usable interface, 3 kill: no such session, 4 busy.
  darban-core mgmt available --conf FILE
  darban-core mgmt status --conf FILE [--timeout SECONDS]    the reply of "status 3", ending with END
  darban-core mgmt kill --conf FILE --name NAME [--timeout SECONDS]   the reply; 0 only when the session was found
`

// Exit statuses.
const (
	exitFailed = 1
	exitNone   = 2
	exitNoSess = 3
	exitBusy   = 4
	exitUsage  = 64
)

const defaultTimeout = 10 * time.Second

func seconds(v string) (time.Duration, error) {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f <= 0 || f > 600 {
		return 0, errors.New("not a number of seconds")
	}
	return time.Duration(f * float64(time.Second)), nil
}

// Run is darban-core mgmt.
func Run(args []string, stdout, stderr io.Writer) int {
	usage := func() int {
		fmt.Fprint(stderr, "ERROR: usage: darban-core mgmt available|status|kill --conf FILE ...\n")
		return exitUsage
	}
	if len(args) == 0 {
		return usage()
	}
	flags := flag.NewFlagSet("mgmt", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var conf, name, timeoutText string
	flags.StringVar(&conf, "conf", "", "")
	flags.StringVar(&name, "name", "", "")
	flags.StringVar(&timeoutText, "timeout", "", "")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || conf == "" {
		return usage()
	}
	timeout := defaultTimeout
	if timeoutText != "" {
		var err error
		if timeout, err = seconds(timeoutText); err != nil {
			return usage()
		}
	}
	endpoint := FromConf(conf)
	command := ""
	switch args[0] {
	case "available":
		if endpoint == nil {
			return exitNone
		}
		return 0
	case "status":
		command = "status 3"
	case "kill":
		if name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "\x00\r\n") {
			return usage()
		}
		command = "kill " + name
	default:
		return usage()
	}
	reply, err := Exchange(endpoint, command, timeout)
	switch {
	case errors.Is(err, ErrNoInterface):
		return exitNone
	case errors.Is(err, ErrBusy):
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return exitBusy
	case err != nil:
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return exitFailed
	}
	for _, line := range reply {
		fmt.Fprintln(stdout, line)
	}
	if args[0] == "kill" {
		text := strings.Join(reply, "\n")
		switch {
		case strings.Contains(text, "SUCCESS: common name '"+name+"' found"):
			return 0
		case strings.Contains(text, "ERROR: common name '"+name+"' not found"):
			return exitNoSess
		}
		return exitFailed
	}
	return 0
}
