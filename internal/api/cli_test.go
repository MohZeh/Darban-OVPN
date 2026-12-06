package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
)

const botUID = 990

// fakeProcess is a process of root, started by sudo for the account of uid sudoUID, with env.
func fakeProcess(sudoUID int, env map[string]string) process {
	return process{
		euid: 0,
		getenv: func(name string) string {
			if name == "SUDO_UID" && sudoUID >= 0 {
				return fmt.Sprint(sudoUID)
			}
			return env[name]
		},
		lookupUID: func(name string) (int, error) {
			if name == BotAccount {
				return botUID, nil
			}
			return -1, errors.New("no such account")
		},
		peer: func() (int, bool, error) { return 1000, false, nil },
	}
}

// watched is stdin that says whether it was read.
type watched struct {
	io.Reader
	read bool
}

func (w *watched) Read(p []byte) (int, error) {
	w.read = true
	return w.Reader.Read(p)
}

func (f *fixture) paths() paths {
	return paths{dir: f.Dir, identity: f.Identity.Path, jobs: f.Jobs.Dir, now: func() time.Time { return f.now }}
}

func runAPI(proc process, at paths, args []string, stdin io.Reader) (int, v1.Response, string) {
	var out, errText bytes.Buffer
	rc := run(proc, at, args, stdin, &out, &errText)
	var resp v1.Response
	json.Unmarshal(out.Bytes(), &resp)
	return rc, resp, errText.String()
}

// SSH-02, the command side: the bot's key runs only darban-core api --bot, as darban-bot through sudo. It refuses a
// command the SSH client asked for without reading anything, reads the request from stdin only, takes no argument,
// is the Telegram channel whatever the request says, and the channel's ceiling holds. The SSH side (no shell, no PTY,
// no forwarding) is G24's.
func TestTheBotsCommand(t *testing.T) {
	f := newFixture(t)
	tg := f.add(identity.Owner, 42)
	request := fmt.Sprintf(`{"verb":"whoami","actor":{"telegram":%d},"params":{}}`, tg.telegram)

	in := &watched{Reader: strings.NewReader(request)}
	rc, resp, _ := runAPI(fakeProcess(botUID, map[string]string{"SSH_ORIGINAL_COMMAND": "cat /etc/shadow"}), f.paths(),
		[]string{"--bot"}, in)
	if rc != v1.ExitFailed || resp.Code != code(t, "bad_request") || in.read {
		t.Errorf("a command of the client: %d, %+v, stdin read: %v", rc, resp, in.read)
	}
	for _, args := range [][]string{{"--bot", "--dir", "/tmp"}, {"--bot", "whoami"}} {
		if rc, _, _ := runAPI(fakeProcess(botUID, nil), f.paths(), args, strings.NewReader(request)); rc != v1.ExitUsage {
			t.Errorf("%v: %d", args, rc)
		}
	}
	if rc, _, errText := runAPI(fakeProcess(1000, nil), f.paths(), []string{"--bot"}, strings.NewReader(request)); rc != v1.ExitFailed || !strings.Contains(errText, BotAccount) {
		t.Errorf("another account: %d, %s", rc, errText)
	}
	notRoot := fakeProcess(botUID, nil)
	notRoot.euid = botUID
	if rc, _, _ := runAPI(notRoot, f.paths(), []string{"--bot"}, strings.NewReader(request)); rc != v1.ExitFailed {
		t.Errorf("without sudo: %d", rc)
	}
	// The channel is closed until root opens it, then its ceiling holds.
	if _, resp, _ := runAPI(fakeProcess(botUID, nil), f.paths(), []string{"--bot"}, strings.NewReader(request)); resp.Code != code(t, "channel_not_allowed") {
		t.Errorf("a closed channel: %+v", resp)
	}
	if rc, _, errText := runAPI(fakeProcess(-1, nil), f.paths(), []string{"access", "--dir", f.Dir, "--channel", "telegram", "--open", "yes",
		"--scopes", "read,manage,settings"}, nil); rc != v1.ExitOK {
		t.Fatalf("root opens the bot: %d, %s", rc, errText)
	}
	rc, resp, _ = runAPI(fakeProcess(botUID, map[string]string{"SSH_ORIGINAL_COMMAND": ""}), f.paths(), []string{"--bot"}, strings.NewReader(request))
	var me v1.Me
	if rc != v1.ExitOK || json.Unmarshal(resp.Result, &me) != nil || me.Person == nil || me.Person.ID != tg.id {
		t.Errorf("whoami through the bot: %d, %+v", rc, resp)
	}
	admin := fmt.Sprintf(`{"verb":"audit.list","actor":{"telegram":%d},"params":{}}`, tg.telegram)
	if _, resp, _ := runAPI(fakeProcess(botUID, nil), f.paths(), []string{"--bot"}, strings.NewReader(admin)); resp.Code != code(t, "channel_not_allowed") {
		t.Errorf("above the ceiling: %+v", resp)
	}
	// The body cannot make itself the panel or root.
	asPanel := fmt.Sprintf(`{"verb":"whoami","session":{"token":%q,"channel":"local","address":%q},"params":{}}`, f.owner.token, home)
	if _, resp, _ := runAPI(fakeProcess(botUID, nil), f.paths(), []string{"--bot"}, strings.NewReader(asPanel)); resp.Code != code(t, "bad_request") {
		t.Errorf("a panel session through the bot: %+v", resp)
	}
	// A Telegram account no person holds may do nothing.
	stranger := `{"verb":"whoami","actor":{"telegram":999999},"params":{}}`
	if _, resp, _ := runAPI(fakeProcess(botUID, nil), f.paths(), []string{"--bot"}, strings.NewReader(stranger)); resp.Code != code(t, "role_forbidden") {
		t.Errorf("an unknown Telegram account: %+v", resp)
	}
	// The account darban-bot cannot reach root's channel either.
	if rc, _, _ := runAPI(fakeProcess(botUID, nil), f.paths(), nil, strings.NewReader(`{"verb":"persons.list","params":{}}`)); rc != v1.ExitFailed {
		t.Errorf("darban-bot as root: %d", rc)
	}
}

// The ways in: root by sudo or as itself; the panel's socket only for a peer of the group darban-api or root.
func TestTheWaysIn(t *testing.T) {
	f := newFixture(t)
	f.Handlers = handlers
	list := `{"verb":"persons.list","params":{}}`
	for _, sudoUID := range []int{-1, 1000} {
		rc, resp, errText := runAPI(fakeProcess(sudoUID, nil), f.paths(), []string{"--dir", f.Dir, "--identity", f.Identity.Path}, strings.NewReader(list))
		if resp.Code != code(t, "not_available") || rc != v1.ExitFailed {
			t.Errorf("root (sudo by %d): %d, %+v, %s", sudoUID, rc, resp, errText)
		}
	}
	peer := fakeProcess(-1, nil)
	whoami := fmt.Sprintf(`{"verb":"whoami","session":{"token":%q,"channel":"local","address":%q},"params":{}}`, f.owner.token, home)
	if rc, _, errText := runAPI(peer, f.paths(), []string{"--socket"}, strings.NewReader(whoami)); rc != v1.ExitFailed || !strings.Contains(errText, PanelGroup) {
		t.Errorf("a peer not of the group: %d, %s", rc, errText)
	}
	peer.peer = func() (int, bool, error) { return 998, true, nil }
	if rc, resp, _ := runAPI(peer, f.paths(), []string{"--socket"}, strings.NewReader(whoami)); rc != v1.ExitOK {
		t.Errorf("a peer of the group: %d, %+v", rc, resp)
	}
	notRoot := fakeProcess(-1, nil)
	notRoot.euid = 1000
	if rc, _, _ := runAPI(notRoot, f.paths(), nil, strings.NewReader(list)); rc != v1.ExitFailed {
		t.Errorf("not root: %d", rc)
	}
	if rc, _, _ := runAPI(fakeProcess(-1, nil), f.paths(), []string{"--nothing"}, strings.NewReader(list)); rc != v1.ExitUsage {
		t.Errorf("a mistake in the command: %d", rc)
	}
	big := strings.NewReader(`{"verb":"whoami","params":{},"x":"` + strings.Repeat("a", 2<<20) + `"}`)
	if rc, resp, _ := runAPI(fakeProcess(-1, nil), f.paths(), nil, big); rc != v1.ExitFailed || resp.Code != code(t, "bad_request") {
		t.Errorf("too large a request: %d, %+v", rc, resp)
	}
	if rc, _, _ := runAPI(fakeProcess(-1, nil), f.paths(), []string{"access", "--channel", "root", "--open", "yes", "--dir", f.Dir}, nil); rc != v1.ExitFailed {
		t.Errorf("root's channel has no access to set: %d", rc)
	}
	if rc, _, _ := runAPI(notRoot, f.paths(), []string{"access", "--dir", f.Dir}, nil); rc != v1.ExitFailed {
		t.Errorf("access by another than root: %d", rc)
	}
}

// The line of the bot's key: restrict, and the one command, and nothing the key itself could add.
func TestTheBotsKeyLine(t *testing.T) {
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGq7mR0bG9lYWRlZGtleWZvcnRlc3RzMDEyMzQ1Njc4OTA="
	line, err := BotKeyLine(key + "\n")
	want := `restrict,command="sudo -n /usr/local/lib/darban/darban-core api --bot" ` + key + " darban-bot"
	if err != nil || line != want {
		t.Errorf("%q, %v", line, err)
	}
	for _, bad := range []string{"", key + " me@laptop", `command="sh" ` + key, "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQ",
		key + "\nssh-ed25519 AAAA", "ssh-ed25519 AAAA,permitopen"} {
		if _, err := BotKeyLine(bad); !errors.Is(err, identity.ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
