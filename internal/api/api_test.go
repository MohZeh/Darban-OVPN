package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/auth"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/strictjson"
)

const (
	origin   = "0123456789abcdef0123456789abcdef"
	password = "violet staple 4 river"
	home     = "127.0.0.1"
)

func TestMain(m *testing.M) {
	identity.HashWorkForTests(1000)
	os.Exit(m.Run())
}

// fixture is the frame in a folder of its own, with a clock the test moves, and an owner signed in on the panel.
type fixture struct {
	*Service
	t     *testing.T
	now   time.Time
	owner member
}

// member is a person of the fixture: their ID, their Telegram account (0 for none) and their panel session.
type member struct {
	id       string
	telegram int64
	token    string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{t: t, now: time.Unix(1_800_000_000, 0)}
	f.Service = New(filepath.Join(dir, "api"), filepath.Join(dir, "varlib", "identity.json"), filepath.Join(dir, "jobs"))
	clock := func() time.Time { return f.now }
	f.Now, f.Auth.Now = clock, clock
	f.Jobs.Now = func() int64 { return f.now.Unix() }
	f.Identity.Origin = func() (string, error) { return origin, nil }
	f.AuditFailed = func(err error) { t.Errorf("audit: %v", err) }
	_, code, err := f.Identity.AddOwner(identity.Request{Channel: identity.Root}, "Owner", "", true)
	if err != nil {
		t.Fatal(err)
	}
	g, err := f.Auth.Setup(auth.Setup{Code: code.Code, Password: password, Channel: auth.Local, Address: home})
	if err != nil {
		t.Fatal(err)
	}
	f.owner = member{id: g.Person, token: g.Token}
	return f
}

// add is one more person of role, added by the owner, with the Telegram account telegram, signed in on the panel.
func (f *fixture) add(role identity.Role, telegram int64) member {
	f.t.Helper()
	by := identity.Request{Channel: identity.Panel, Actor: identity.Actor{Person: f.owner.id}, Rechecked: true}
	_, code, err := f.Identity.Add(by, identity.NewPerson{Name: fmt.Sprintf("%s %d", role, telegram), Role: role,
		Telegram: telegram, SetupLink: true})
	if err != nil {
		f.t.Fatal(err)
	}
	g, err := f.Auth.Setup(auth.Setup{Code: code.Code, Password: password, Channel: auth.Local, Address: home})
	if err != nil {
		f.t.Fatal(err)
	}
	return member{id: g.Person, telegram: telegram, token: g.Token}
}

// generous lifts the rate limits for a test that sends many requests at one time.
func generous(t *testing.T) {
	t.Helper()
	savedCaller, savedPersons := callerRate, personRates
	callerRate = rate{Burst: 1e9, PerSecond: 1e9}
	personRates = map[identity.Role]rate{}
	for r := range savedPersons {
		personRates[r] = callerRate
	}
	t.Cleanup(func() { callerRate, personRates = savedCaller, savedPersons })
}

func (f *fixture) send(way Way, req v1.Request) v1.Response {
	f.t.Helper()
	if req.Params == nil {
		req.Params = json.RawMessage(`{}`)
	}
	body, err := json.Marshal(req)
	if err != nil {
		f.t.Fatal(err)
	}
	return f.Serve(way, body)
}

func session(m member) *v1.Session {
	return &v1.Session{Token: m.token, Channel: v1.ChannelLocal, Address: home}
}

func (f *fixture) panel(m member, verb, params string) v1.Response {
	f.t.Helper()
	return f.send(Socket, v1.Request{Verb: verb, Session: session(m), Params: json.RawMessage(params)})
}

func (f *fixture) bot(actor v1.Actor, verb, params string) v1.Response {
	f.t.Helper()
	return f.send(Bot, v1.Request{Verb: verb, Actor: &actor, Params: json.RawMessage(params)})
}

// code is the code of a name of the table.
func code(t *testing.T, name string) string {
	t.Helper()
	e, ok := v1.ErrorByName(name)
	if !ok {
		t.Fatalf("no code %s", name)
	}
	return e.Code
}

// stub answers a verb with an empty result of its type, and counts its calls.
func stub(calls map[string]int) Handler {
	return func(s *Service, c *Call) (Outcome, error) {
		calls[c.Verb.Name]++
		return Outcome{Result: c.Verb.Result()}, nil
	}
}

// example is a verb's example of api/v1/examples.
type example struct {
	Request  v1.Request  `json:"request"`
	Response v1.Response `json:"response"`
}

func readExample(t *testing.T, verb string) example {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "api", "v1", "examples", verb+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var e example
	if err := json.Unmarshal(data, &e); err != nil {
		t.Fatalf("%s: %v", verb, err)
	}
	return e
}

// The role × channel × verb table (G8b): every verb of the table, asked by root, by each role on the panel, and by
// each role and sales through the bot, with the params of its example, is answered as the channel's ceiling, then
// the one check of internal/identity, then the handler say, and in that order; no refused request reaches a handler.
func TestEveryRoleChannelAndVerb(t *testing.T) {
	f := newFixture(t)
	generous(t)
	ceiling := map[Way][]identity.Scope{
		Socket: {identity.ScopeRead, identity.ScopeManage, identity.ScopeSettings, identity.ScopeAdmin},
		Bot:    {identity.ScopeRead, identity.ScopeManage, identity.ScopeSettings},
	}
	if err := f.WriteAccess(identity.Panel, ChannelAccess{Open: true, Scopes: ceiling[Socket]}); err != nil {
		t.Fatal(err)
	}
	if err := f.WriteAccess(identity.Telegram, ChannelAccess{Open: true, Scopes: ceiling[Bot]}); err != nil {
		t.Fatal(err)
	}
	// Every verb the core has built gets a handler, the frame's own and those G8c will answer, so that root, whose
	// verbs are the persons' and the users' only (internal/identity), is in the table too.
	calls := map[string]int{}
	f.Handlers = map[string]Handler{}
	for _, name := range identity.Verbs() {
		if identity.Built(name) {
			f.Handlers[name] = stub(calls)
		}
	}
	for name := range handlers {
		if f.Handlers[name] == nil {
			t.Fatalf("%s has a handler but is not built in internal/identity", name)
		}
	}

	type caller struct {
		name string
		way  Way
		req  identity.Request
		send func(verb string, params json.RawMessage) v1.Response
	}
	callers := []caller{{"root", Sudo, identity.Request{Channel: identity.Root},
		func(verb string, params json.RawMessage) v1.Response {
			return f.send(Sudo, v1.Request{Verb: verb, Params: params})
		}}}
	for i, role := range []identity.Role{identity.Owner, identity.Operator, identity.Viewer, identity.Agent, identity.Buyer} {
		m := f.add(role, int64(100+i))
		callers = append(callers,
			caller{"panel " + string(role), Socket, identity.Request{Channel: identity.Panel, Actor: identity.Actor{Person: m.id}},
				func(verb string, params json.RawMessage) v1.Response {
					return f.send(Socket, v1.Request{Verb: verb, Session: session(m), Params: params})
				}},
			caller{"bot " + string(role), Bot, identity.Request{Channel: identity.Telegram, Actor: identity.Actor{Person: m.id}},
				func(verb string, params json.RawMessage) v1.Response {
					return f.send(Bot, v1.Request{Verb: verb, Actor: &v1.Actor{Telegram: m.telegram}, Params: params})
				}})
	}
	callers = append(callers, caller{"bot sales", Bot,
		identity.Request{Channel: identity.Telegram, Actor: identity.Actor{Service: identity.Sales}},
		func(verb string, params json.RawMessage) v1.Response {
			return f.send(Bot, v1.Request{Verb: verb, Actor: &v1.Actor{Service: "sales"}, Params: params})
		}})

	allowed := map[string]int{}
	cases := 0
	for _, verb := range identity.Verbs() {
		v, ok := v1.Lookup(verb)
		if !ok {
			t.Fatalf("%s is not in api/v1", verb)
		}
		scope, _ := identity.ScopeOf(verb)
		params := readExample(t, verb).Request.Params
		for _, c := range callers {
			if c.way == Socket && preSession[verb] {
				continue // TestSignInOnThePanel
			}
			cases++
			want := ""
			if c.way != Sudo && !slices.Contains(ceiling[c.way], scope) {
				want = code(t, "channel_not_allowed")
			} else if _, err := f.Identity.Check(c.req, verb); err != nil {
				want = failure(err, v.Area, "").Code
			} else if f.Handlers[verb] == nil {
				want = code(t, "not_available")
			}
			before := calls[verb]
			resp := c.send(verb, params)
			ran := calls[verb] > before
			switch {
			case want == "" && (resp.Status != v1.StatusOK || !ran):
				t.Errorf("%s, %s: %+v, the handler ran: %v; want ok", c.name, verb, resp, ran)
			case want != "" && (resp.Code != want || ran):
				t.Errorf("%s, %s: %s %s (%s), the handler ran: %v; want %s", c.name, verb, resp.Error, resp.Code,
					resp.Detail, ran, want)
			case want == "":
				allowed[c.name]++
			}
		}
	}
	if cases < len(identity.Verbs())*(len(callers)-1) {
		t.Errorf("only %d cases", cases)
	}
	for _, c := range callers {
		if allowed[c.name] == 0 {
			t.Errorf("%s may use no verb at all", c.name)
		}
	}
}

// The panel signs in through the frame without a session, and every other verb needs one.
func TestSignInOnThePanel(t *testing.T) {
	f := newFixture(t)
	login := fmt.Sprintf(`{"person":%q,"password":%q,"channel":"local","address":%q}`, f.owner.id, password, home)
	resp := f.send(Socket, v1.Request{Verb: "auth.login", Params: json.RawMessage(login)})
	var g v1.Granted
	if resp.Status != v1.StatusOK || json.Unmarshal(resp.Result, &g) != nil || g.Person != f.owner.id || len(g.Token) != 64 {
		t.Fatalf("login: %+v", resp)
	}
	m := member{id: g.Person, token: g.Token}
	if resp := f.panel(m, "whoami", `{}`); resp.Status != v1.StatusOK {
		t.Errorf("whoami with the new session: %+v", resp)
	}
	if resp := f.send(Socket, v1.Request{Verb: "auth.login", Session: session(m), Params: json.RawMessage(login)}); resp.Code != code(t, "bad_request") {
		t.Errorf("a login with a session: %+v", resp)
	}
	if resp := f.send(Socket, v1.Request{Verb: "whoami"}); resp.Code != code(t, "bad_request") {
		t.Errorf("a verb without a session: %+v", resp)
	}
	wrong := strings.Replace(login, password, "amber lantern 7 field", 1)
	if resp := f.send(Socket, v1.Request{Verb: "auth.login", Params: json.RawMessage(wrong)}); resp.Code != code(t, "bad_credentials") {
		t.Errorf("a wrong password: %+v", resp)
	}
	if resp := f.panel(m, "auth.logout", `{}`); resp.Status != v1.StatusOK {
		t.Errorf("logout: %+v", resp)
	}
	if resp := f.panel(m, "whoami", `{}`); resp.Code != code(t, "session_expired") {
		t.Errorf("whoami after logout: %+v", resp)
	}
	if resp := f.panel(member{token: strings.Repeat("ab", 32)}, "whoami", `{}`); resp.Code != code(t, "session_expired") {
		t.Errorf("a token of no session: %+v", resp)
	}
}

// The six verbs that need the password again pass the check on the panel only with it, checked by internal/auth:
// Request.Rechecked is set there, and never by the body (B4-09, item 7 of G8b).
func TestThePasswordAgain(t *testing.T) {
	f := newFixture(t)
	var seen []bool
	f.Handlers = map[string]Handler{"persons.add": func(s *Service, c *Call) (Outcome, error) {
		seen = append(seen, c.Request.Rechecked)
		return Outcome{Result: &v1.PersonAdded{}}, nil
	}, "whoami": whoami}
	params := `{"name":"Reza","role":"agent","setup_link":true}`
	add := func(recheck *v1.Recheck) v1.Response {
		return f.send(Socket, v1.Request{Verb: "persons.add", Session: session(f.owner), Recheck: recheck, Params: json.RawMessage(params)})
	}
	if resp := add(nil); resp.Code != code(t, "reauth_required") {
		t.Errorf("without the password: %+v", resp)
	}
	if resp := add(&v1.Recheck{Password: "amber lantern 7 field"}); resp.Code != code(t, "bad_credentials") {
		t.Errorf("a wrong password: %+v", resp)
	}
	f.now = f.now.Add(auth.LongestWait)
	if resp := add(&v1.Recheck{Password: password}); resp.Status != v1.StatusOK {
		t.Errorf("with the password: %+v", resp)
	}
	if !slices.Equal(seen, []bool{true}) {
		t.Errorf("the handler ran %v", seen)
	}
	// A recheck with a verb that does not need it is refused before any hash.
	resp := f.send(Socket, v1.Request{Verb: "whoami", Session: session(f.owner), Recheck: &v1.Recheck{Password: password}})
	if resp.Code != code(t, "bad_request") {
		t.Errorf("a recheck with whoami: %+v", resp)
	}
	// "rechecked" in the body, at the top or in the params, in any case, is an unknown key.
	for _, body := range []string{
		fmt.Sprintf(`{"verb":"persons.add","rechecked":true,"session":{"token":%q,"channel":"local","address":%q},"params":%s}`, f.owner.token, home, params),
		fmt.Sprintf(`{"verb":"persons.add","session":{"token":%q,"channel":"local","address":%q},"params":{"name":"Reza","role":"agent","Rechecked":true}}`, f.owner.token, home),
	} {
		if resp := f.Serve(Socket, []byte(body)); resp.Code != code(t, "bad_request") {
			t.Errorf("%s: %+v", body, resp)
		}
	}
	if len(seen) != 1 {
		t.Errorf("the handler ran %v", seen)
	}
	// Through Telegram, never, whatever the ceiling.
	tg := f.add(identity.Owner, 77)
	if err := f.WriteAccess(identity.Telegram, ChannelAccess{Open: true, Scopes: Scopes}); err != nil {
		t.Fatal(err)
	}
	if resp := f.bot(v1.Actor{Telegram: tg.telegram}, "persons.add", params); resp.Code != code(t, "never_from_telegram") {
		t.Errorf("through Telegram: %+v", resp)
	}
}

// H5: an object the caller does not own is not_found, never forbidden, and is not touched.
func TestAnObjectOfAnotherIsNotFound(t *testing.T) {
	f := newFixture(t)
	generous(t)
	mine, theirs := f.add(identity.Agent, 0), f.add(identity.Agent, 0)
	owners := map[string]string{strings.Repeat("a", 32): mine.id, strings.Repeat("b", 32): theirs.id}
	touched := 0
	f.Handlers = map[string]Handler{"users.get": func(s *Service, c *Call) (Outcome, error) {
		user := c.Params.(*v1.UserRef).User
		if !c.Reaches(owners[user]) {
			return Outcome{}, identity.ErrNotFound
		}
		touched++
		return Outcome{Result: &v1.User{ID: user}, Target: user}, nil
	}}
	ask := func(m member, user string) v1.Response {
		return f.panel(m, "users.get", fmt.Sprintf(`{"user":%q}`, user))
	}
	if resp := ask(mine, strings.Repeat("a", 32)); resp.Status != v1.StatusOK {
		t.Errorf("their own: %+v", resp)
	}
	if resp := ask(mine, strings.Repeat("b", 32)); resp.Error != v1.NotFound || resp.Code != "DRB-USER-204" {
		t.Errorf("another's: %+v", resp)
	}
	if resp := ask(f.owner, strings.Repeat("b", 32)); resp.Status != v1.StatusOK {
		t.Errorf("the owner reaches every one: %+v", resp)
	}
	if touched != 2 {
		t.Errorf("touched %d", touched)
	}
}

// The ceiling of a channel: the bot is closed until root opens it, and reaches only the scopes root gave it; the
// panel reaches what root left open. The interface itself has no verb that changes either.
func TestTheCeilingOfAChannel(t *testing.T) {
	f := newFixture(t)
	tg := f.add(identity.Owner, 42)
	actor := v1.Actor{Telegram: tg.telegram}
	if resp := f.bot(actor, "whoami", `{}`); resp.Code != code(t, "channel_not_allowed") {
		t.Errorf("the bot before it is opened: %+v", resp)
	}
	if err := f.WriteAccess(identity.Telegram, ChannelAccess{Open: true, Scopes: DefaultAccess().Telegram.Scopes}); err != nil {
		t.Fatal(err)
	}
	if resp := f.bot(actor, "whoami", `{}`); resp.Status != v1.StatusOK {
		t.Errorf("whoami through the bot: %+v", resp)
	}
	if resp := f.bot(actor, "audit.list", `{}`); resp.Code != code(t, "channel_not_allowed") {
		t.Errorf("an admin verb through the bot's default ceiling: %+v", resp)
	}
	var me v1.Me
	json.Unmarshal(f.bot(actor, "whoami", `{}`).Result, &me)
	if slices.Contains(me.Verbs, "audit.list") || !slices.Contains(me.Verbs, "whoami") {
		t.Errorf("whoami lists the verbs above the ceiling: %v", me.Verbs)
	}
	if err := f.WriteAccess(identity.Panel, ChannelAccess{Open: true, Scopes: []identity.Scope{identity.ScopeRead}}); err != nil {
		t.Fatal(err)
	}
	if resp := f.panel(f.owner, "audit.list", `{}`); resp.Code != code(t, "channel_not_allowed") {
		t.Errorf("an admin verb on a panel of read only: %+v", resp)
	}
	if err := f.WriteAccess(identity.Panel, ChannelAccess{Open: false, Scopes: Scopes}); err != nil {
		t.Fatal(err)
	}
	if resp := f.panel(f.owner, "whoami", `{}`); resp.Code != code(t, "channel_not_allowed") {
		t.Errorf("a closed panel: %+v", resp)
	}
	if err := f.WriteAccess(identity.Root, ChannelAccess{Open: false, Scopes: []identity.Scope{}}); err == nil {
		t.Error("root's channel has no access to set")
	}
	os.WriteFile(filepath.Join(f.Dir, AccessFile), []byte(`{"version":1,"panel":{"open":true,"scopes":[]},"Panel":{}}`), 0o600)
	if resp := f.panel(f.owner, "whoami", `{}`); resp.Code != code(t, "internal") {
		t.Errorf("a damaged access file opens nothing: %+v", resp)
	}
	for _, verb := range identity.Verbs() {
		if strings.HasPrefix(verb, "access") || strings.Contains(verb, "ceiling") {
			t.Errorf("%s: the interface changes its own access", verb)
		}
	}
}

// H2: the frame refuses, before anything is decoded or done, a key it does not have, a key twice, and two keys that
// differ only in letter case, in the frame and in the params; and a body that is not one JSON document.
func TestTheParserRefusesBeforeDecoding(t *testing.T) {
	f := newFixture(t)
	calls := map[string]int{}
	f.Handlers = map[string]Handler{"whoami": stub(calls)}
	s := fmt.Sprintf(`"session":{"token":%q,"channel":"local","address":%q}`, f.owner.token, home)
	for _, body := range []string{
		``, `[]`, `null`, `{"verb":"whoami"}`, `{} {}`,
		`{"verb":"whoami",` + s + `,"params":{},"extra":1}`,
		`{"verb":"whoami","verb":"whoami",` + s + `,"params":{}}`,
		`{"verb":"whoami","Verb":"whoami",` + s + `,"params":{}}`,
		`{"VERB":"whoami",` + s + `,"params":{}}`,
		`{"verb":"whoami",` + s + `,"params":{"x":1}}`,
		`{"verb":"whoami",` + s + `,"params":[]}`,
		`{"verb":"whoami",` + s + `,"params":{},"request_id":"has space"}`,
		`{"verb":"whoami",` + s + `,"actor":{"telegram":5},"params":{}}`,
		"{\"verb\":\"who\xffami\"," + s + `,"params":{}}`,
	} {
		if resp := f.Serve(Socket, []byte(body)); resp.Code != code(t, "bad_request") && resp.Code != code(t, "unknown_verb") {
			t.Errorf("%q: %+v", body, resp)
		}
	}
	if calls["whoami"] != 0 {
		t.Errorf("a refused request reached the handler %d times", calls["whoami"])
	}
	if resp := f.Serve(Socket, []byte(`{"verb":"no.such",`+s+`,"params":{}}`)); resp.Code != code(t, "unknown_verb") {
		t.Errorf("an unknown verb: %+v", resp)
	}
	if resp := f.Serve(Socket, []byte(`{"verb":"whoami",`+s+`,"params":{}}`)); resp.Status != v1.StatusOK {
		t.Errorf("the request well formed: %+v", resp)
	}
}

// The real responses of the verbs the frame answers match their examples in api/v1/examples: the same status, a
// result of the verb's type read strictly, and the same keys.
func TestTheResponsesMatchTheExamples(t *testing.T) {
	f := newFixture(t)
	f.panel(f.owner, "whoami", `{}`) // an entry for audit.list
	for _, verb := range []string{"hello", "whoami", "audit.list", "jobs.list"} {
		e := readExample(t, verb)
		e.Request.Session, e.Request.Recheck, e.Request.RequestID = session(f.owner), nil, ""
		resp := f.send(Socket, e.Request)
		if resp.Status != e.Response.Status {
			t.Errorf("%s: %+v", verb, resp)
			continue
		}
		v, _ := v1.Lookup(verb)
		if err := strictjson.Decode(resp.Result, v.Result()); err != nil {
			t.Errorf("%s: the result is not of its type: %v", verb, err)
		}
		var got, want map[string]json.RawMessage
		json.Unmarshal(resp.Result, &got)
		json.Unmarshal(e.Response.Result, &want)
		for k := range want {
			if _, ok := got[k]; !ok {
				t.Errorf("%s: the example has %q, the response does not: %s", verb, k, resp.Result)
			}
		}
		for k := range got {
			if _, ok := want[k]; !ok {
				t.Errorf("%s: the response has %q, the example does not", verb, k)
			}
		}
	}
}
