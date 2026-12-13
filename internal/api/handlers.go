package api

import (
	"fmt"
	"slices"
	"sort"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/auth"
	"github.com/MohZeh/Darban-OVPN/internal/buildinfo"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
)

// handlers are the verbs the frame answers (G8b): its own, the jobs of G15 it reads, and the panel's sign-in. Every
// other verb of the table is answered by G8c, and until then is not_available. A handler runs only after the
// admission of Serve: none is reached any other way.
var handlers = map[string]Handler{
	"hello":       hello,
	"whoami":      whoami,
	"audit.list":  auditList,
	"audit.get":   auditGet,
	"jobs.list":   jobsList,
	"jobs.get":    jobsGet,
	"auth.login":  authLogin,
	"auth.setup":  authSetup,
	"auth.logout": authLogout,
}

// reachable are the verbs of names the call's way may use now: those its channel is open for, with a handler.
func (s *Service) reachable(c *Call, names []string) []string {
	out := []string{}
	for _, name := range names {
		scope, ok := identity.ScopeOf(name)
		if ok && s.Handlers[name] != nil && s.open(c.Request.Channel, scope) == nil {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// hello is the verb hello: the contract's version, the core's, and the verbs the caller may use here.
func hello(s *Service, c *Call) (Outcome, error) {
	var names []string
	for _, name := range identity.Verbs() {
		if _, err := s.Identity.Check(c.Request, name); err == nil {
			names = append(names, name)
		}
	}
	return Outcome{Result: &v1.Hello{API: "v1", Version: buildinfo.Version, Verbs: s.reachable(c, names)}}, nil
}

// whoami is the verb whoami: the person, the role, and the verbs they may use on this channel, now.
func whoami(s *Service, c *Call) (Outcome, error) {
	me, err := s.Identity.Whoami(c.Request)
	if err != nil {
		return Outcome{}, err
	}
	out := v1.Me{Role: string(me.Role), Verbs: s.reachable(c, me.Verbs)}
	if p := me.Person; p != nil {
		out.Person = &v1.Person{ID: p.ID, Name: p.Name, Role: string(p.Role), Disabled: p.Disabled, Origin: p.Origin,
			Version: p.Version, Created: p.Created, HasPassword: p.HasPassword, TOTP: p.TOTP, Telegram: p.Telegram}
	}
	return Outcome{Result: &out}, nil
}

// jobStates are the states jobs.list filters by.
var jobStates = []string{v1.JobQueued, v1.JobRunning, v1.JobDone, v1.JobFailed, v1.JobInterrupted, v1.JobPartial}

// jobsList is the verb jobs.list: the jobs, the latest first, read from their files each time. The frame keeps none
// in memory, so a job is read the same by any process of the interface, before and after it restarts.
func jobsList(s *Service, c *Call) (Outcome, error) {
	state := c.Params.(*v1.JobsListParams).State
	if state != "" && !slices.Contains(jobStates, state) {
		return Outcome{}, fmt.Errorf("%w: no job state %q", identity.ErrInvalid, state)
	}
	list, err := s.Jobs.List(state, 0)
	if err != nil {
		return Outcome{}, err
	}
	out := v1.Jobs{Jobs: []v1.Job{}}
	for _, j := range list {
		out.Jobs = append(out.Jobs, j.API())
	}
	return Outcome{Result: &out}, nil
}

// jobsGet is the verb jobs.get.
func jobsGet(s *Service, c *Call) (Outcome, error) {
	id := c.Params.(*v1.IDParams).ID
	j, err := s.Jobs.Get(id)
	if err != nil {
		return Outcome{Target: id}, err
	}
	out := j.API()
	return Outcome{Result: &out, Target: id}, nil
}

func granted(g auth.Granted) *v1.Granted {
	return &v1.Granted{Session: g.Session, Token: g.Token, Person: g.Person, Expires: g.Expires}
}

// authLogin is the verb auth.login, before any session: internal/auth checks the person, under the attempts of the
// address.
func authLogin(s *Service, c *Call) (Outcome, error) {
	p := c.Params.(*v1.AuthLoginParams)
	g, err := s.Auth.Login(auth.Login{Person: p.Person, Password: p.Password, Code: p.Code, Channel: auth.Channel(p.Channel),
		Address: p.Address})
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Result: granted(g), Target: g.Person}, nil
}

// authSetup is the verb auth.setup, before any session. A password that was set and a session that did not open is
// partial: the code is used, so the same request would only fail.
func authSetup(s *Service, c *Call) (Outcome, error) {
	p := c.Params.(*v1.AuthSetupParams)
	g, err := s.Auth.Setup(auth.Setup{Code: p.Code, Password: p.Password, Channel: auth.Channel(p.Channel), Address: p.Address})
	if err != nil && g.Person != "" {
		return Outcome{Result: granted(g), Target: g.Person, Partial: []v1.Partial{{What: partSession, ID: g.Person,
			Detail: "the password is set, but no session was opened: sign in with it"}}}, nil
	}
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Result: granted(g), Target: g.Person}, nil
}

// authLogout is the verb auth.logout: the session of the request ends.
func authLogout(s *Service, c *Call) (Outcome, error) {
	if err := s.Auth.Logout(c.Use); err != nil {
		return Outcome{}, err
	}
	return Outcome{Result: &v1.Done{}, Target: c.Session}, nil
}
