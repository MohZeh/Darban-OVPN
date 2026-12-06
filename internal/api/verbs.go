package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/clijson"
	"github.com/MohZeh/Darban-OVPN/internal/eventlog"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/linkd"
	"github.com/MohZeh/Darban-OVPN/internal/node"
	"github.com/MohZeh/Darban-OVPN/internal/settings"
	"github.com/MohZeh/Darban-OVPN/internal/strictjson"
	"github.com/MohZeh/Darban-OVPN/internal/users"
)

// The verbs of G8c (#148), behind the frame: each runs only after the whole admission of Serve, and follows the
// result rule (N30-13). What touches OpenVPN goes through the node layer (internal/node), and so through the one path
// to the management interface (internal/mgmt). What changes the CA, a profile file or a link is the same act_
// function of darban the menu runs, through its command with --json: that action reads the state itself and checks
// every precondition again under the CA lock, and its result document becomes ok, partial or failed (FromResult).
// The handlers check here only what decides the answer to this caller: whether it reaches the object (H5), and
// whether the profile may be handed out at all (H4). No field of a request carries the state of the server.
func init() {
	for name, h := range map[string]Handler{
		"status":          status,
		"sessions.list":   sessionsList,
		"sessions.end":    sessionsEnd,
		"shares.create":   sharesCreate,
		"shares.list":     sharesList,
		"shares.end":      sharesEnd,
		"events.since":    eventsSince,
		"profiles.revoke": profilesRevoke,
		"profiles.add":    profilesAdd,
	} {
		handlers[name] = h
	}
}

// The places of the server the verbs of G8c act on, by default.
const (
	DefaultUsers      = "/var/lib/darban/users"
	DefaultEvents     = "/var/lib/darban/events"
	DefaultLinks      = "/run/darban-links"
	DefaultServerConf = "/etc/openvpn/server/server.conf"
	DefaultDarban     = "/usr/local/sbin/darban"
)

// Host is the server the verbs of G8c act on.
type Host struct {
	Users  *users.Store
	Node   *node.Node
	Links  string
	Events *eventlog.Log
	// Darban runs a command of darban, given with --json, and returns its standard output, whatever its exit status:
	// the document says how it ended. An error is a command that could not be run, or wrote no document.
	Darban func(args ...string) ([]byte, error)
	// QR is the QR code of a text, as SVG.
	QR func(text string) (string, error)
	// Settings are the files settings.get reads (G17); Geo is the folder of the name lists.
	Settings settings.Files
	Geo      string
}

// LocalHost is this server: its users, OpenVPN through server.conf, darban's command at path.
func LocalHost(usersDir, eventsDir, links, serverConf, darban string, id *identity.Store) *Host {
	return &Host{
		Users:  &users.Store{Dir: usersDir, Identity: id},
		Node:   node.Local(serverConf),
		Links:  links,
		Events: &eventlog.Log{Dir: eventsDir},
		Settings: settings.Files{Config: DefaultConfig, Address: DefaultAddress, ServerConf: serverConf,
			Endpoints: DefaultEndpoints},
		Geo: DefaultGeo,
		Darban: func(args ...string) ([]byte, error) {
			cmd := exec.Command(darban, args...)
			var out bytes.Buffer
			cmd.Stdout = &out
			err := cmd.Run()
			var exit *exec.ExitError
			if errors.As(err, &exit) && out.Len() > 0 {
				err = nil
			}
			return out.Bytes(), err
		},
		QR: func(text string) (string, error) {
			// The text goes on stdin, never on a command line another process could read.
			cmd := exec.Command("qrencode", "-t", "SVG", "-o", "-")
			cmd.Stdin = strings.NewReader(text)
			out, err := cmd.Output()
			return string(out), err
		},
	}
}

func (s *Service) host() (*Host, error) {
	if s.Host == nil {
		return nil, fmt.Errorf("%w: the server of the verbs is not set", ErrInternal)
	}
	return s.Host, nil
}

// darban runs one command of darban, a group and a verb, with --json and opts, then words after "--", so no value of
// a request is ever read as an option. It returns what was left undone and the records of the action.
func (h *Host) darban(group, verb string, opts []string, words ...string) ([]v1.Partial, []clijson.Record, error) {
	args := append(append([]string{group, verb, "--json"}, opts...), "--")
	out, err := h.Darban(append(args, words...)...)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: darban %s %s: %v", ErrInternal, group, verb, err)
	}
	var doc clijson.ResultDoc
	if err := strictjson.Decode(bytes.TrimSpace(out), &doc); err != nil || doc.Kind != "result" {
		return nil, nil, fmt.Errorf("%w: darban %s %s wrote no result document", ErrInternal, group, verb)
	}
	partial, err := FromResult(doc)
	return partial, doc.Records, err
}

// owner is who holds a profile now, from the users' store: the user, and the person who owns that user.
func (h *Host) owner(profile string) (string, string, bool) {
	u, err := h.Users.Holder(profile)
	if err != nil {
		return "", "", false
	}
	return u.ID, u.Owner, true
}

// reach is whether the call reaches the objects of the user a person owns: a profile no user holds only by a caller
// that reaches every user.
func (c *Call) reach(person string, held bool) bool {
	if !held {
		return c.Decision.Access == identity.All
	}
	return c.Reaches(person)
}

// user is the user id, when the call reaches them; any other is not_found (H5).
func (h *Host) user(c *Call, id string) (*users.User, error) {
	u, err := h.Users.Read(id)
	if err != nil {
		return nil, err
	}
	if !c.Reaches(u.Owner) {
		return nil, identity.ErrNotFound
	}
	return u, nil
}

// profile is the user's profile, when the call reaches the user and the profile is one of theirs.
func (h *Host) profile(c *Call, ref v1.ProfileRef) (*users.User, *users.Profile, error) {
	u, err := h.user(c, ref.User)
	if err != nil {
		return nil, nil, err
	}
	for i := range u.Profiles {
		if p := &u.Profiles[i]; p.ID == ref.Profile && p.Status != users.ProfileRemoved {
			return u, p, nil
		}
	}
	return nil, nil, identity.ErrNotFound
}

// apiUser is a user as the contract shows them.
func apiUser(u users.UserView) (*v1.User, error) {
	data, err := json.Marshal(u)
	if err != nil {
		return nil, err
	}
	var out v1.User
	if err := strictjson.Decode(data, &out); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInternal, err)
	}
	return &out, nil
}

// userNow is the user id as the store holds them now, after a command changed them.
func (h *Host) userNow(id string) (*v1.User, error) {
	u, err := h.Users.Read(id)
	if err != nil {
		return nil, err
	}
	return apiUser(u.View())
}

// status is the verb status: darban status --json, with the free addresses of the VPN network.
func status(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	out, err := h.Darban("status", "--json")
	if err != nil {
		return Outcome{}, fmt.Errorf("%w: darban status: %v", ErrInternal, err)
	}
	var doc clijson.StatusDoc
	if err := strictjson.Decode(bytes.TrimSpace(out), &doc); err != nil || doc.Kind != "status" {
		return Outcome{}, fmt.Errorf("%w: darban status wrote no status document", ErrInternal)
	}
	r := v1.ServerStatus{Ok: doc.Ok, Counts: v1.StatusCounts(doc.Counts), Checks: []v1.StatusCheck{}}
	for _, check := range doc.Checks {
		r.Checks = append(r.Checks, v1.StatusCheck(check))
	}
	if n := doc.Network; n != nil {
		r.Network = &v1.VPNNetwork{CIDR: n.CIDR, PoolSize: n.PoolSize, Connected: n.Connected, Free: n.Free}
	}
	return Outcome{Result: &r}, nil
}

// sessionsList is the verb sessions.list: the connections now, of one user or one profile, that the caller reaches.
// The client's real address is shown, and nothing depends on it (H9).
func sessionsList(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	p := c.Params.(*v1.SessionsListParams)
	if p.User != "" {
		if _, err := h.user(c, p.User); err != nil {
			return Outcome{Target: p.User}, err
		}
	}
	list, err := h.Node.Sessions(h.owner, c.reach, p.User, p.Profile)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Result: &v1.VPNSessions{Sessions: list}, Target: p.User}, nil
}

// sessionsEnd is the verb sessions.end. The node reads the connections again just before it ends one: an ID the
// caller listed may be gone, or another's, and then nothing is ended (not_found).
func sessionsEnd(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	id := c.Params.(*v1.SessionsEndParams).Session
	if _, err := h.Node.End(h.owner, c.reach, id); err != nil {
		if errors.Is(err, node.ErrNoConn) {
			return Outcome{Target: id}, fmt.Errorf("%w: no session %s", identity.ErrNotFound, id)
		}
		return Outcome{Target: id}, err
	}
	return Outcome{Result: &v1.Removed{ID: id}, Target: id}, nil
}

var linkID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// share is a link as the contract shows it, when the call reaches its profile.
func (h *Host) share(c *Call, l linkd.Link) (v1.Share, bool) {
	user, person, held := h.owner(l.Name)
	if !held || !c.reach(person, held) {
		return v1.Share{}, false
	}
	transport := l.Transport
	if transport == "" {
		transport = h.Node.Transport()
	}
	return v1.Share{ID: l.Key, User: user, Profile: l.Name, Transport: transport, Created: l.Created, Expires: l.Expires}, true
}

// sharesList is the verb shares.list: the links that still work, of one user or one profile, that the caller reaches.
// Neither their address nor their QR code: those are shown once, by shares.create.
func sharesList(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	p := c.Params.(*v1.SharesListParams)
	if p.User != "" {
		if _, err := h.user(c, p.User); err != nil {
			return Outcome{Target: p.User}, err
		}
	}
	links, err := linkd.Links(h.Links)
	if err != nil {
		return Outcome{}, err
	}
	out := v1.Shares{Shares: []v1.Share{}}
	for _, l := range links {
		sh, ok := h.share(c, l)
		if ok && (p.User == "" || sh.User == p.User) && (p.Profile == "" || sh.Profile == p.Profile) {
			out.Shares = append(out.Shares, sh)
		}
	}
	return Outcome{Result: &out, Target: p.User}, nil
}

// sharesEnd is the verb shares.end: darban profile end-link, which ends the link under the CA lock and the lock of
// the link files, and finds again there whether it is still open.
func sharesEnd(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	id := c.Params.(*v1.SharesEndParams).Share
	if !linkID.MatchString(id) {
		return Outcome{Target: id}, fmt.Errorf("%w: no share %s", identity.ErrNotFound, id)
	}
	links, err := linkd.Links(h.Links)
	if err != nil {
		return Outcome{}, err
	}
	found := false
	for _, l := range links {
		if l.Key == id {
			_, found = h.share(c, l)
		}
	}
	if !found {
		return Outcome{Target: id}, fmt.Errorf("%w: no share %s", identity.ErrNotFound, id)
	}
	partial, _, err := h.darban("profile", "end-link", nil, id)
	if err != nil {
		return Outcome{Target: id}, err
	}
	return Outcome{Result: &v1.Removed{ID: id}, Partial: partial, Target: id}, nil
}

// sharesCreate is the verb shares.create: a temporary link for one profile, with its transport and its lifetime,
// through darban profile link. Its address and its QR code are in this response only.
func sharesCreate(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	p := c.Params.(*v1.SharesCreateParams)
	if p.Transport != v1.TransportUDP && p.Transport != v1.TransportTCP {
		return Outcome{}, fmt.Errorf("%w: the transport is udp or tcp", identity.ErrInvalid)
	}
	if p.Lifetime != 0 && (p.Lifetime < 60 || p.Lifetime > 604800) {
		return Outcome{}, fmt.Errorf("%w: the lifetime is 60 to 604800 seconds, or 0 for the server's", identity.ErrInvalid)
	}
	u, prof, err := h.profile(c, p.ProfileRef)
	if err != nil {
		return Outcome{Target: p.Profile}, err
	}
	// H4, here for the answer's code; darban checks it again under the CA lock.
	if _, err := h.Users.Servable(prof.ID); err != nil {
		return Outcome{Target: p.Profile}, err
	}
	opts := []string{"--user", u.ID, "--protocol", p.Transport}
	if p.Lifetime != 0 {
		opts = append(opts, "--lifetime", strconv.FormatInt(p.Lifetime, 10))
	}
	partial, records, err := h.darban("profile", "link", opts, prof.ID)
	if err != nil {
		return Outcome{Target: p.Profile}, err
	}
	share, ok := madeShare(records)
	if !ok {
		return Outcome{Target: p.Profile}, fmt.Errorf("%w: darban profile link said no link", ErrInternal)
	}
	share.User, share.Profile, share.Transport = u.ID, prof.ID, p.Transport
	share.Created = s.now().Unix()
	if qr, err := h.QR(share.URL); err == nil && strings.Contains(qr, "<svg") {
		share.QRSVG = qr
	} else {
		partial = append(partial, v1.Partial{What: "qr", ID: share.ID, Detail: "the link works, but its QR code could not be made"})
	}
	return Outcome{Result: &share, Partial: partial, Target: share.ID}, nil
}

// madeShare is the link of the record share of darban profile link.
func madeShare(records []clijson.Record) (v1.Share, bool) {
	for _, r := range records {
		if r.Kind != "share" {
			continue
		}
		id, expires, url := r.Fields["id"], r.Fields["expires"], r.Fields["url"]
		if id == nil || expires == nil || url == nil {
			return v1.Share{}, false
		}
		at, err := strconv.ParseInt(*expires, 10, 64)
		if err != nil {
			return v1.Share{}, false
		}
		return v1.Share{ID: *id, Expires: at, URL: *url}, true
	}
	return v1.Share{}, false
}

// eventsSince is the verb events.since: the events after the cursor that the caller reaches. Every event names its
// node and its engine. An event of no user (a change of settings) only a caller that reaches every user sees.
func eventsSince(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	p := c.Params.(*v1.EventsSinceParams)
	if p.Limit < 0 || p.Limit > eventlog.MaxLimit {
		return Outcome{}, fmt.Errorf("%w: the limit is 0 to %d", identity.ErrInvalid, eventlog.MaxLimit)
	}
	owners := map[string]string{}
	keep := func(e v1.Event) bool {
		if e.User == "" {
			return c.Decision.Access == identity.All
		}
		owner, seen := owners[e.User]
		if !seen {
			if u, err := h.Users.Read(e.User); err == nil {
				owner = u.Owner
			} else {
				owner = "-"
			}
			owners[e.User] = owner
		}
		return owner != "-" && c.Reaches(owner) || c.Decision.Access == identity.All
	}
	list, next, err := h.Events.Since(p.Since, p.Limit, keep)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Result: &v1.Events{Events: list, Next: next}}, nil
}

// profilesRevoke is the verb profiles.revoke: the whole revocation of darban profile revoke, as the menu does it, in
// the CA and then a CRL that lists it, never only the change of the profile's state in the users' store. A CA that
// revoked it and a CRL that was not published is partial (B4-05), never failed.
func profilesRevoke(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	ref := *c.Params.(*v1.ProfileRef)
	u, prof, err := h.profile(c, ref)
	if err != nil {
		return Outcome{Target: ref.Profile}, err
	}
	partial, _, err := h.darban("profile", "revoke", []string{"--yes", "--user", u.ID}, prof.ID)
	if err != nil {
		return Outcome{Target: ref.Profile}, err
	}
	now, err := h.userNow(u.ID)
	if err != nil {
		return Outcome{Target: ref.Profile}, err
	}
	return Outcome{Result: now, Partial: partial, Target: ref.Profile}, nil
}

// profilesAdd is the verb profiles.add: darban profile add, strict as every command of darban is. A step the menu
// warns about and goes on from (a certificate issued that its user could not take) is partial here, never ok.
func profilesAdd(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	p := c.Params.(*v1.ProfilesAddParams)
	u, err := h.user(c, p.User)
	if err != nil {
		return Outcome{Target: p.User}, err
	}
	if u.Status != users.Active {
		return Outcome{Target: p.User}, fmt.Errorf("%w: the user is %s", users.ErrNotServable, u.Status)
	}
	args := []string{u.ID}
	if p.Name != "" {
		args = append(args, p.Name)
	}
	partial, _, err := h.darban("profile", "add", nil, args...)
	if err != nil {
		return Outcome{Target: p.User}, err
	}
	now, err := h.userNow(u.ID)
	if err != nil {
		return Outcome{Target: p.User}, err
	}
	return Outcome{Result: now, Partial: partial, Target: p.User}, nil
}
