package api

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/strictjson"
)

// Usage is the help of darban-core api.
const Usage = `Usage:
  darban-core api [--dir DIR] [--identity FILE] [--jobs DIR] [the server's options]
      One request of the machine interface on stdin, one response on stdout, as root: the channel root.
  darban-core api --bot
      The bot's: the only command its SSH key runs, as the account darban-bot through sudo. It takes no other
      argument, refuses a command the SSH client asked for, and reads the request on stdin only.
  darban-core api --socket [--dir DIR] [--identity FILE] [--jobs DIR] [the server's options]
      One connection of darban-api.socket, the web panel's: the peer must be root or of the group darban-api.
  The server's options, each with its default: --users /var/lib/darban/users, --events /var/lib/darban/events,
      --links /run/darban-links, --server-conf /etc/openvpn/server/server.conf, --darban /usr/local/sbin/darban,
      --backups /var/backups/darban-pki, --uploads /run/darban-restore.
  darban-core api access [--dir DIR]
  darban-core api access --channel panel|telegram --open yes|no --scopes read,manage,... [--dir DIR]
      Show, or set, which channel is open and its ceiling: root's, from the SSH menu.
The exit status is 0 for ok, 3 for partial, 1 for failed, and 2 for a mistake in the command.
`

// The accounts of the ways in.
const (
	// BotAccount is the system account of the bot's channel: no real shell, one key, one command.
	BotAccount = "darban-bot"
	// PanelGroup is the group whose processes may connect to the panel's socket.
	PanelGroup = "darban-api"
	// BotCommand is the command of the bot's key: sudo lets darban-bot run exactly this, with
	// SSH_ORIGINAL_COMMAND kept, so the core itself refuses a command the client asked for.
	BotCommand = "sudo -n /usr/local/lib/darban/darban-core api --bot"
)

// process is what the entry point learns from the process it runs in. Main fills it from the system; a test gives
// its own.
type process struct {
	euid   int
	getenv func(string) string
	// lookupUID is the uid of a system account by its name.
	lookupUID func(name string) (int, error)
	// peer is the uid of the process at the other end of stdin, a Unix socket, and whether it is root or of
	// PanelGroup.
	peer func() (uid int, allowed bool, err error)
}

func systemProcess(stdin *os.File) process {
	return process{
		euid:   os.Geteuid(),
		getenv: os.Getenv,
		lookupUID: func(name string) (int, error) {
			u, err := user.Lookup(name)
			if err != nil {
				return -1, err
			}
			return strconv.Atoi(u.Uid)
		},
		peer: func() (int, bool, error) {
			uid, err := peerUID(stdin)
			if err != nil {
				return -1, false, err
			}
			if uid == 0 {
				return uid, true, nil
			}
			return uid, inGroup(uid, PanelGroup), nil
		},
	}
}

// inGroup reports whether the account of uid is of the group name, as its primary group or a supplementary one.
func inGroup(uid int, name string) bool {
	g, err := user.LookupGroup(name)
	if err != nil {
		return false
	}
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return false
	}
	groups, err := u.GroupIds()
	return err == nil && (u.Gid == g.Gid || slices.Contains(groups, g.Gid))
}

// paths are the stores the entry point opens, and its clock (the system's when nil).
type paths struct {
	dir, identity, jobs string
	now                 func() time.Time
	// The server of the verbs of G8c; "" is the default of each.
	users, events, links, serverConf, darban, backups, uploads string
}

func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// Main is darban-core api.
func Main(args []string, stdin *os.File, stdout, stderr io.Writer) int {
	return run(systemProcess(stdin), paths{dir: DefaultDir, identity: DefaultIdentity, jobs: DefaultJobs}, args, stdin, stdout,
		stderr)
}

func run(proc process, at paths, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "access" {
		return accessCommand(proc, at, args[1:], stdout, stderr)
	}
	way, err := wayIn(proc, &at, args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, Usage)
		return v1.ExitOK
	}
	if err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		if errors.Is(err, errUsage) {
			fmt.Fprint(stderr, Usage)
			return v1.ExitUsage
		}
		return v1.ExitFailed
	}
	s := New(at.dir, at.identity, at.jobs)
	s.Host = LocalHost(or(at.users, DefaultUsers), or(at.events, DefaultEvents), or(at.links, DefaultLinks),
		or(at.serverConf, DefaultServerConf), or(at.darban, DefaultDarban), s.Identity)
	s.Host.Backups, s.Host.Uploads = or(at.backups, DefaultBackups), or(at.uploads, DefaultUploads)
	if at.now != nil {
		s.Now, s.Auth.Now = at.now, at.now
		s.Jobs.Now = func() int64 { return at.now().Unix() }
	}
	s.AuditFailed = func(err error) { fmt.Fprintf(stderr, "WARNING: the audit entry was not written: %v\n", err) }
	var resp v1.Response
	if way == Bot && proc.getenv("SSH_ORIGINAL_COMMAND") != "" {
		// The client asked for a command of its own: the key runs only this one, and the request is read from stdin
		// alone. Nothing of the client's command is read or kept.
		resp = s.Refuse(way, fmt.Errorf("%w: the bot's key runs no command of the client's; send the request on stdin", ErrBadRequest))
	} else {
		body, err := io.ReadAll(io.LimitReader(stdin, strictjson.MaxSize+1))
		switch {
		case err != nil:
			resp = s.Refuse(way, fmt.Errorf("%w: the request could not be read: %v", ErrBadRequest, err))
		case len(body) > strictjson.MaxSize:
			resp = s.Refuse(way, fmt.Errorf("%w: a request is at most %d bytes", ErrBadRequest, strictjson.MaxSize))
		default:
			resp = s.Serve(way, body)
		}
	}
	out, err := json.Marshal(resp)
	if err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return v1.ExitFailed
	}
	if _, err := stdout.Write(append(out, '\n')); err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
	}
	return resp.Status.Exit()
}

var errUsage = errors.New("usage")

// wayIn is the way a request comes in, from how the process was started: the bot's command, the panel's socket, or
// root. A way the process is not is refused: the channel is never the caller's to choose.
func wayIn(proc process, at *paths, args []string) (Way, error) {
	if len(args) > 0 && args[0] == "--bot" {
		if len(args) != 1 {
			return "", fmt.Errorf("%w: --bot takes no other argument", errUsage)
		}
		if proc.euid != 0 {
			return "", errors.New("the bot's command runs as root, through sudo")
		}
		bot, err := proc.lookupUID(BotAccount)
		if err != nil {
			return "", fmt.Errorf("the bot's account %s is not there: %v", BotAccount, err)
		}
		if uid, err := strconv.Atoi(proc.getenv("SUDO_UID")); err != nil || uid != bot {
			return "", fmt.Errorf("only the account %s runs the bot's command", BotAccount)
		}
		return Bot, nil
	}
	flags := flag.NewFlagSet("darban-core api", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	socket := flags.Bool("socket", false, "")
	flags.StringVar(&at.dir, "dir", at.dir, "")
	flags.StringVar(&at.identity, "identity", at.identity, "")
	flags.StringVar(&at.jobs, "jobs", at.jobs, "")
	flags.StringVar(&at.users, "users", at.users, "")
	flags.StringVar(&at.events, "events", at.events, "")
	flags.StringVar(&at.links, "links", at.links, "")
	flags.StringVar(&at.serverConf, "server-conf", at.serverConf, "")
	flags.StringVar(&at.darban, "darban", at.darban, "")
	flags.StringVar(&at.backups, "backups", at.backups, "")
	flags.StringVar(&at.uploads, "uploads", at.uploads, "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return "", err
		}
		return "", fmt.Errorf("%w: %v", errUsage, err)
	}
	if flags.NArg() > 0 {
		return "", fmt.Errorf("%w: no argument %q", errUsage, flags.Arg(0))
	}
	if proc.euid != 0 {
		return "", errors.New("darban-core api runs as root")
	}
	if *socket {
		uid, allowed, err := proc.peer()
		if err != nil {
			return "", fmt.Errorf("the caller of the socket is not known: %v", err)
		}
		if !allowed {
			return "", fmt.Errorf("the process of uid %d is neither root nor of the group %s", uid, PanelGroup)
		}
		return Socket, nil
	}
	if bot, err := proc.lookupUID(BotAccount); err == nil {
		if uid, err := strconv.Atoi(proc.getenv("SUDO_UID")); err == nil && uid == bot {
			return "", fmt.Errorf("the account %s uses darban-core api --bot", BotAccount)
		}
	}
	return Sudo, nil
}

// Refuse is the response failed for err, before the request is read: audited as any other.
func (s *Service) Refuse(way Way, err error) v1.Response {
	resp := failure(err, v1.AreaCore, "")
	e := v1.AuditEntry{Time: s.now().Unix(), Caller: string(way), Channel: string(way.Channel()), Verb: "-",
		Status: resp.Status, Code: resp.Code}
	if aerr := s.audit(e); aerr != nil && s.AuditFailed != nil {
		s.AuditFailed(aerr)
	}
	return resp
}

// accessCommand is darban-core api access: root shows or sets a channel's access.
func accessCommand(proc process, at paths, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("darban-core api access", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", at.dir, "")
	channel := flags.String("channel", "", "")
	open := flags.String("open", "", "")
	scopes := flags.String("scopes", "", "")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		fmt.Fprint(stderr, Usage)
		return v1.ExitUsage
	}
	if proc.euid != 0 {
		fmt.Fprintln(stderr, "ERROR: only root shows or sets the access of the machine interface")
		return v1.ExitFailed
	}
	s := &Service{Dir: *dir}
	if *channel != "" {
		c, err := parseAccess(*open, *scopes)
		if err != nil {
			fmt.Fprintf(stderr, "ERROR: %v\n", err)
			fmt.Fprint(stderr, Usage)
			return v1.ExitUsage
		}
		if err := s.WriteAccess(identity.Channel(*channel), c); err != nil {
			fmt.Fprintf(stderr, "ERROR: %v\n", err)
			return v1.ExitFailed
		}
	} else if *open != "" || *scopes != "" {
		fmt.Fprint(stderr, Usage)
		return v1.ExitUsage
	}
	a, err := s.ReadAccess()
	if err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return v1.ExitFailed
	}
	out, _ := json.MarshalIndent(a, "", "  ")
	fmt.Fprintln(stdout, string(out))
	return v1.ExitOK
}

var scopeList = regexp.MustCompile(`^[a-z]+(,[a-z]+)*$`)

func parseAccess(open, scopes string) (ChannelAccess, error) {
	c := ChannelAccess{Scopes: []identity.Scope{}}
	switch open {
	case "yes":
		c.Open = true
	case "no":
	default:
		return c, errors.New("--open is yes or no")
	}
	if scopes != "" {
		if !scopeList.MatchString(scopes) {
			return c, errors.New("--scopes is a list of scopes, separated by commas")
		}
		for _, sc := range strings.Split(scopes, ",") {
			c.Scopes = append(c.Scopes, identity.Scope(sc))
		}
	}
	return c, nil
}

// keyForm is one OpenSSH public key: its type, its base64 body, and no options or comment.
var keyForm = regexp.MustCompile(`^(ssh-ed25519|ecdsa-sha2-nistp256|ecdsa-sha2-nistp384|ecdsa-sha2-nistp521|sk-ssh-ed25519@openssh\.com) [A-Za-z0-9+/]+={0,3}$`)

// BotKeyLine is the line of ~darban-bot/.ssh/authorized_keys for the bot's public key (G24 writes it, and removes it
// when the channel is turned off). restrict closes the PTY, every forwarding, the agent and X11; command runs the
// interface whatever the client asked for. A key with options or a comment of its own is refused.
func BotKeyLine(publicKey string) (string, error) {
	key := strings.TrimSpace(publicKey)
	if !keyForm.MatchString(key) {
		return "", fmt.Errorf("%w: one OpenSSH public key, ed25519 or ECDSA, without options or a comment", identity.ErrInvalid)
	}
	return fmt.Sprintf("restrict,command=%q %s darban-bot", BotCommand, key), nil
}
