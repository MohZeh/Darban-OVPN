// Package api is the frame of the machine interface, darban-core api (G8b): one JSON request in, one JSON response
// out, by one of three ways in, each a channel of internal/identity. Every request goes through one admission, in
// one order, before any handler runs, and no handler is reached any other way (docs/design/machine-api.md):
//
//  1. the way in names the channel; the body never does;
//  2. the request is parsed strictly (H2: no unknown key, no key twice, no two keys that differ only in case), and
//     its parts must fit the way in;
//  3. the verb is one of the table;
//  4. the channel is open, and the verb's scope is within its ceiling;
//  5. the caller's rate limit;
//  6. the verb's params, parsed strictly;
//  7. who asks: the panel's session (with the password again, when sent), the bot's actor, or root;
//  8. the one check of internal/identity (H3): the person as the directory holds them now, their role, the channel,
//     the password again, and how far they reach (all, or only their own);
//  9. the person's rate limit;
//  10. request_id: a retry gets the first answer, and acts once;
//  11. the handler; what it did becomes ok, partial or failed (N30-13);
//  12. the audit entry.
//
// Nothing costly runs before step 5: no password is hashed, and no store but the frame's small ones is rewritten
// (B4-10).
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"time"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/auth"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/jobs"
	"github.com/MohZeh/Darban-OVPN/internal/strictjson"
)

// Where the frame keeps its stores, and the stores it reads, on a server.
const (
	DefaultDir      = "/var/lib/darban/api"
	DefaultIdentity = "/var/lib/darban/identity.json"
	DefaultJobs     = "/var/lib/darban/jobs"
)

// Way is how a request came in. It is known from the process, never from the request: the channel follows from it.
type Way string

const (
	// Sudo is root on the server: darban-core api, run as root.
	Sudo Way = "sudo"
	// Socket is the web panel: one connection of darban-api.socket, from a process of the group darban-api.
	Socket Way = "socket"
	// Bot is the bot: SSH as the account darban-bot, whose key runs only darban-core api --bot, through sudo.
	Bot Way = "bot"
)

// Channel is the channel of internal/identity a way in is.
func (w Way) Channel() identity.Channel {
	switch w {
	case Sudo:
		return identity.Root
	case Socket:
		return identity.Panel
	case Bot:
		return identity.Telegram
	}
	return ""
}

// Service is the frame on one server.
type Service struct {
	// Dir holds the frame's own stores: access.json, rate.json, requests.json and requests.key, audit.jsonl,
	// downloads.json.
	Dir      string
	Identity *identity.Store
	Auth     *auth.Service
	Jobs     *jobs.Store
	// Bans is audit.list's read hook for the addresses banned now. New reads those of the panel's sign-in; G34 adds
	// those its firewall holds. Nothing of the interface lifts or sets one.
	Bans func() ([]v1.Ban, error)
	Now  func() time.Time
	// Host is the server the verbs of G8c act on (verbs.go).
	Host *Host
	// Handlers are the verbs the frame answers, by name: handlers, unless a test gives its own.
	Handlers map[string]Handler
	// AuditFailed is told when an audit entry could not be written: the response stays what the verb did.
	AuditFailed func(error)
}

// New is the frame with its stores in dir, the identity directory at identityFile, and the jobs in jobsDir.
func New(dir, identityFile, jobsDir string) *Service {
	a := auth.New(identityFile)
	s := &Service{Dir: dir, Identity: a.Identity, Auth: a, Jobs: jobs.Open(jobsDir), Handlers: handlers,
		Host: LocalHost(DefaultUsers, DefaultEvents, DefaultLinks, DefaultServerConf, DefaultDarban, a.Identity)}
	s.Bans = s.signInBans
	return s
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) signInBans() ([]v1.Ban, error) {
	out := []v1.Ban{}
	for _, ch := range auth.Channels {
		bans, err := s.Auth.Bans(ch)
		if err != nil {
			return nil, err
		}
		for _, b := range bans {
			out = append(out, v1.Ban{Channel: string(b.Channel), Address: b.Address, Until: b.Until, Bans: b.Bans})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Until > out[j].Until })
	return out, nil
}

// Call is one admitted request, as its handler gets it.
type Call struct {
	Way  Way
	Verb v1.Verb
	// Request is who asks, as the check saw them: set from the way in and the session or actor, never from the body.
	Request identity.Request
	// Decision is the check's answer. Access identity.Own means the handler reaches only the caller's own objects,
	// and one of another is not_found (Reaches).
	Decision identity.Decision
	// Params is a pointer to the verb's params type, decoded and validated.
	Params any
	// Session is the panel session's ID; Use is how it was used, for the verbs of internal/auth.
	Session string
	Use     auth.Use
	// Gen is the generation of the install the request was admitted under, "" when there is none.
	Gen string
	// RequestID is the request's request_id, "" when it sent none: for sales, the order ID of a payment (G23).
	RequestID string
}

// Reaches reports whether the call may touch an object owned by owner: always with Access All, and only the caller's
// own with Access Own. A handler answers not_found for an object it may not reach (H5), never forbidden.
func (c *Call) Reaches(owner string) bool {
	switch c.Decision.Access {
	case identity.All:
		return true
	case identity.Own:
		return owner != "" && c.Decision.Person != nil && owner == c.Decision.Person.ID
	}
	return false
}

// Outcome is what a handler did. Result is of the verb's result type. Partial says what was left undone, when
// something was: then the response is partial, never ok. Target is the object acted on, for the audit.
type Outcome struct {
	Result  any
	Partial []v1.Partial
	Target  string
}

// Handler answers one verb, after the admission. An error is a refusal or a fault; it means nothing was changed
// (N30-13), and the request_id is given back: a handler that changed something and then failed, or that cannot know
// whether something was changed, returns an Outcome with Partial instead (unread, unknownEffect).
type Handler func(s *Service, c *Call) (Outcome, error)

// readOnly are the verbs that change nothing: a fault of one after its handler ran is failed. Any other verb is taken
// as one that acted, so a verb missing here is only told with more care.
var readOnly = map[string]bool{"hello": true, "whoami": true, "audit.list": true, "audit.get": true, "jobs.list": true,
	"jobs.get": true, "status": true, "events.since": true, "sessions.list": true, "shares.list": true,
	"settings.get": true, "settings.pending": true, "dns.lists": true, "plans.list": true, "plans.get": true,
	"agents.credit_get": true, "agents.credit_ledger": true, "backup.list": true, "backup.download_part": true,
	"restore.preview": true, "update.list": true}

var (
	requestIDForm = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
	verbForm      = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,63}$`)
)

// preSession are the panel's verbs that come before any session: internal/auth runs the one check itself, for the
// person they name, under the attempts of the address.
var preSession = map[string]bool{"auth.login": true, "auth.setup": true}

// Serve answers one request that came in by way. Whatever the body, it never panics (FuzzServe), the response it
// returns passes v1.Response.Validate, and every request leaves one audit entry.
func (s *Service) Serve(way Way, body []byte) (resp v1.Response) {
	entry := v1.AuditEntry{Time: s.now().Unix(), Caller: string(way), Channel: string(way.Channel()), Verb: "-"}
	area := v1.AreaCore
	defer func() {
		if err := resp.Validate(); err != nil {
			resp = failure(fmt.Errorf("%w: the response breaks the result rule: %v", ErrInternal, err), area, resp.RequestID)
		}
		entry.Status, entry.Code, entry.RequestID = resp.Status, resp.Code, resp.RequestID
		if err := s.audit(entry); err != nil && s.AuditFailed != nil {
			s.AuditFailed(err)
		}
	}()
	c, req, err := s.admit(way, body, &entry)
	if c != nil {
		area = c.Verb.Area
	}
	id := ""
	if req != nil {
		id = req.RequestID
	}
	if err != nil {
		return failure(err, area, id)
	}
	begun, stored, err := s.begin(c, req)
	if err != nil {
		return failure(err, area, id)
	}
	if stored != nil {
		stored.RequestID = id
		return *stored
	}
	resp = s.run(c, &entry)
	resp.RequestID = id
	if begun != nil {
		if err := s.finish(begun, resp); err != nil {
			// The verb acted; only its record for a retry is missing. The request stays pending, as begin wrote it, so
			// the next retry finds it as interrupted, and never runs it again.
			resp.Detail = "the result could not be kept for a retry of this request_id: " + err.Error()
		}
	}
	return resp
}

// admit is steps 1 to 9 of the admission. It returns the request as parsed as soon as it is, for its request_id.
func (s *Service) admit(way Way, body []byte, entry *v1.AuditEntry) (*Call, *v1.Request, error) {
	ch := way.Channel()
	if ch == "" {
		return nil, nil, fmt.Errorf("%w: no way in %q", ErrBadRequest, way)
	}
	var req v1.Request
	if err := v1.Decode(body, &req); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	if req.RequestID != "" && !requestIDForm.MatchString(req.RequestID) {
		req.RequestID = ""
		return nil, &req, fmt.Errorf("%w: a request_id is 1 to 64 letters, digits and . _ : -", ErrBadRequest)
	}
	if verbForm.MatchString(req.Verb) {
		entry.Verb = req.Verb
	} else {
		entry.Verb = "-"
	}
	if err := fits(way, &req); err != nil {
		return nil, &req, err
	}
	verb, known := v1.Lookup(req.Verb)
	scope, inTable := identity.ScopeOf(req.Verb)
	if !known || !inTable {
		return nil, &req, fmt.Errorf("%w: %q", identity.ErrUnknownVerb, req.Verb)
	}
	c := &Call{Way: way, Verb: verb, RequestID: req.RequestID}
	if s.Host != nil {
		c.Gen = jobs.InstalledGen(s.Host.Script)
	}
	if err := s.open(ch, scope); err != nil {
		return c, &req, err
	}
	if err := s.take(callerKey(way, &req), callerRate); err != nil {
		return c, &req, err
	}
	c.Params = verb.Params()
	if err := v1.Decode(req.Params, c.Params); err != nil {
		if strictjson.IsRefused(err) {
			return c, &req, fmt.Errorf("%w: params: %v", ErrBadRequest, err)
		}
		return c, &req, fmt.Errorf("%w: %v", identity.ErrInvalid, err)
	}
	if ch == identity.Panel && preSession[req.Verb] {
		// internal/auth checks the person it names itself, under the attempts of the address (Login, Setup).
		c.Request = identity.Request{Channel: identity.Panel}
		return c, &req, nil
	}
	if err := s.who(c, &req); err != nil {
		return c, &req, err
	}
	entry.Person = c.Request.Actor.Person
	d, err := s.Identity.Check(c.Request, req.Verb)
	if err != nil {
		return c, &req, err
	}
	c.Decision = d
	entry.Role = string(d.Role)
	if ch != identity.Root {
		if err := s.take(personKey(c), personRate(d.Role)); err != nil {
			return c, &req, err
		}
	}
	return c, &req, nil
}

// fits refuses a request whose parts do not fit the way it came in: the panel sends a session (none before one
// begins), the bot an actor, root neither; only the panel sends the password again.
func fits(way Way, req *v1.Request) error {
	switch way {
	case Sudo:
		if req.Session != nil || req.Actor != nil || req.Recheck != nil {
			return fmt.Errorf("%w: root sends no session, actor or recheck", ErrBadRequest)
		}
	case Socket:
		if req.Actor != nil {
			return fmt.Errorf("%w: the panel sends no actor", ErrBadRequest)
		}
		if preSession[req.Verb] != (req.Session == nil) {
			return fmt.Errorf("%w: the panel sends a session with every verb but auth.login and auth.setup", ErrBadRequest)
		}
		if req.Recheck != nil && !identity.NeedsRecheck(req.Verb) {
			return fmt.Errorf("%w: recheck is sent only with a verb that needs the password again", ErrBadRequest)
		}
	case Bot:
		if req.Session != nil || req.Recheck != nil {
			return fmt.Errorf("%w: the bot sends an actor, and no session or recheck", ErrBadRequest)
		}
		if req.Actor == nil {
			return fmt.Errorf("%w: the bot names its actor", ErrBadRequest)
		}
	}
	return nil
}

// who sets the identity request of c: root; the panel's person, from their session, with the password checked
// again by internal/auth when the request sends it; or the bot's actor, a person by their Telegram account or the
// service sales. Request.Rechecked is set here only by internal/auth, never from the body.
func (s *Service) who(c *Call, req *v1.Request) error {
	switch c.Way {
	case Sudo:
		c.Request = identity.Request{Channel: identity.Root}
	case Socket:
		c.Use = auth.Use{Token: req.Session.Token, Channel: auth.Channel(req.Session.Channel), Address: req.Session.Address}
		var cur auth.Current
		var err error
		if req.Recheck != nil {
			cur, err = s.Auth.Recheck(auth.Recheck{Use: c.Use, Password: req.Recheck.Password, Code: req.Recheck.Code})
		} else {
			cur, err = s.Auth.Session(c.Use)
		}
		if err != nil {
			return err
		}
		c.Request, c.Session = cur.Request, cur.Session
	case Bot:
		if req.Actor.Service != "" {
			if identity.Role(req.Actor.Service) != identity.Sales {
				return fmt.Errorf("%w: the only service is sales", ErrBadRequest)
			}
			c.Request = identity.Request{Channel: identity.Telegram, Actor: identity.Actor{Service: identity.Sales}}
			return nil
		}
		person, err := s.Identity.ByTelegram(req.Actor.Telegram)
		if errors.Is(err, identity.ErrNotFound) {
			// A Telegram account no person holds may do nothing; which, it is not told.
			return identity.ErrForbidden
		}
		if err != nil {
			return err
		}
		c.Request = identity.Request{Channel: identity.Telegram, Actor: identity.Actor{Person: person}}
	}
	return nil
}

// run is the handler, and the rule of its result: ok only when everything was done, partial when something was
// not, failed when nothing was changed. A fault in the answer of a verb that acted is no "nothing was changed": it is
// partial, with an empty result of the verb's type. A handler that panics ends the process, and its request stays
// pending.
func (s *Service) run(c *Call, entry *v1.AuditEntry) v1.Response {
	h := s.Handlers[c.Verb.Name]
	if h == nil {
		return failure(fmt.Errorf("%w: %s is not answered by the machine interface yet (G8c)", identity.ErrNotBuilt,
			c.Verb.Name), c.Verb.Area, "")
	}
	out, err := h(s, c)
	entry.Target = out.Target
	if err != nil && len(out.Partial) == 0 {
		return failure(err, c.Verb.Area, "")
	}
	var raw json.RawMessage
	if err == nil {
		raw, err = encoded(c.Verb, out.Result)
	}
	if err != nil {
		if readOnly[c.Verb.Name] {
			return failure(err, c.Verb.Area, "")
		}
		target := out.Target
		if target == "" {
			target = "-"
		}
		out.Partial = unread(out.Partial, target, "it was done, but its result could not be given: look at the state")
		if raw, err = encoded(c.Verb, c.Verb.Result()); err != nil {
			raw = json.RawMessage(`{}`)
		}
	}
	if len(out.Partial) > 0 {
		return v1.Response{Status: v1.StatusPartial, Result: raw, Partial: out.Partial}
	}
	return v1.Response{Status: v1.StatusOK, Result: raw}
}

// encoded is a result as JSON, when it is one of the verb's type.
func encoded(verb v1.Verb, result any) (json.RawMessage, error) {
	if result == nil || reflect.TypeOf(result) != reflect.TypeOf(verb.Result()) {
		return nil, fmt.Errorf("%w: %s answered %T, not %T", ErrInternal, verb.Name, result, verb.Result())
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInternal, err)
	}
	if string(raw) == "null" {
		return nil, fmt.Errorf("%w: %s answered nothing", ErrInternal, verb.Name)
	}
	return raw, nil
}
