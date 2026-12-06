package auth

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/ledger"
	"github.com/MohZeh/Darban-OVPN/internal/strictjson"
)

// Usage is the part of darban-core's usage about the panel's sign-in.
const Usage = `
darban-core auth VERB --dir DIR: the web panel's sign-in (docs/design/panel-sign-in.md). DIR holds identity.json,
  sessions.json and the attempts of each channel. Each verb reads one JSON object on standard input, so no secret is
  ever on a command line, and prints one JSON object. "channel" is local, vpn or internet; "address" is the IP address
  of the caller's own connection.
  login                {person, password, code?, channel, address} -> {session, token, person, expires}
  setup                {code, password, channel, address} -> {session, token, person, expires}
  session              {token, channel, address} -> {session, person}
  logout               {token, channel, address}
  sessions             {token, channel, address} -> {sessions: [{id, channel, address, created, seen, current}]}
  sessions-end         {token, channel, address, id}
  sessions-end-others  {token, channel, address}
  recheck              {token, channel, address, password, code?} -> {session, person, rechecked}
  password             {token, channel, address, password, code?, new_password}
  totp-enroll          {token, channel, address, password, code?} -> {secret, uri}
  totp-confirm         {token, channel, address, code}
  totp-disable         {token, channel, address, password, code?}
darban-core auth bans --dir DIR --channel CHANNEL       prints the addresses banned now
darban-core auth unban --dir DIR --channel CHANNEL --address ADDRESS
A store that cannot be read is "ERROR: damaged: PATH: REASON" with exit status 3, and is left as it was. A refusal is
"REFUSED: REASON" with exit status 4: sign_in_failed, totp_required, setup_failed, no_session, weak_password,
"address_banned until TIME" or "slow_down until TIME" (seconds since the epoch), ... Other errors exit 1.
`

var errUsage = errors.New("usage")

// Run is darban-core auth.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	err := run(args, stdin, stdout)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprint(stderr, Usage)
		return 2
	case errors.Is(err, ledger.ErrDamaged):
		fmt.Fprintf(stderr, "ERROR: %s\n", err)
		return 3
	case refusal(err):
		fmt.Fprintf(stderr, "REFUSED: %s\n", err)
		return 4
	}
	fmt.Fprintf(stderr, "ERROR: %s\n", err)
	return 1
}

func refusal(err error) bool {
	var bad *strictjson.Error
	for _, e := range []error{ErrSignIn, ErrTOTPRequired, ErrSetup, ErrSession, ErrBanned, ErrSlowDown,
		identity.ErrForbidden, identity.ErrNotFound, identity.ErrInvalid, identity.ErrPassword, identity.ErrNotBuilt,
		identity.ErrNotTelegram, identity.ErrRecheck} {
		if errors.Is(err, e) {
			return true
		}
	}
	return errors.As(err, &bad)
}

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	flags := flag.NewFlagSet("auth", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "")
	channel := flags.String("channel", "", "")
	address := flags.String("address", "", "")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || *dir == "" {
		return errUsage
	}
	rootOnly := args[0] == "bans" || args[0] == "unban"
	if rootOnly != (*channel != "") || (args[0] == "unban") != (*address != "") {
		return errUsage
	}
	s := New(filepath.Join(*dir, "identity.json"))
	read := func(v any) error { return strictjson.Read(stdin, v) }
	var out any
	var err error
	switch args[0] {
	case "login":
		var in Login
		if err = read(&in); err == nil {
			out, err = s.Login(in)
		}
	case "setup":
		var in Setup
		if err = read(&in); err == nil {
			out, err = s.Setup(in)
		}
	case "session", "logout", "sessions", "sessions-end-others":
		var in Use
		if err = read(&in); err != nil {
			break
		}
		switch args[0] {
		case "session":
			out, err = s.Session(in)
		case "logout":
			err = s.Logout(in)
		case "sessions":
			var list []SessionView
			list, err = s.List(in)
			out = map[string]any{"sessions": list}
		default:
			err = s.EndOthers(in)
		}
	case "sessions-end":
		var in struct {
			Use
			ID string `json:"id"`
		}
		if err = read(&in); err == nil {
			err = s.End(in.Use, in.ID)
		}
	case "recheck", "totp-enroll", "totp-disable":
		var in Recheck
		if err = read(&in); err != nil {
			break
		}
		switch args[0] {
		case "recheck":
			var cur Current
			if cur, err = s.Recheck(in); err == nil {
				out = map[string]any{"session": cur.Session, "person": cur.Person, "rechecked": cur.Request.Rechecked}
			}
		case "totp-enroll":
			out, err = s.TOTPEnroll(in)
		default:
			err = s.TOTPDisable(in)
		}
	case "password":
		var in ChangePassword
		if err = read(&in); err == nil {
			err = s.Password(in)
		}
	case "totp-confirm":
		var in Confirm
		if err = read(&in); err == nil {
			err = s.TOTPConfirm(in)
		}
	case "bans":
		var bans []Ban
		bans, err = s.Bans(Channel(*channel))
		out = map[string]any{"bans": bans}
	case "unban":
		err = s.Unban(Channel(*channel), *address)
	default:
		return errUsage
	}
	if err != nil {
		return err
	}
	if out == nil {
		out = map[string]any{}
	}
	enc := json.NewEncoder(stdout)
	return enc.Encode(out)
}
