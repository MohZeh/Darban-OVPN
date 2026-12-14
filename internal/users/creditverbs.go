package users

import (
	"errors"
	"fmt"
	"sort"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
)

// CreditView is an agent's credit as the verbs show it: the balance, the cap or none, how many of their users are
// active now, and the plans opened for them.
type CreditView struct {
	Agent       string
	Balance     int
	Cap         *int
	ActiveUsers int
	Plans       []string
}

// LedgerPage is the answer of agents.credit_ledger: one agent's entries, the latest first.
type LedgerPage struct {
	Entries     []Entry
	Total, Page int
	Pages       int
}

// agent checks that id is an agent the decision reaches: one who is in the directory with the role agent, and for
// an agent, themself. Any other is not_found, the same answer as for one who is not there (H5).
func (s *Store) agent(d identity.Decision, id string) error {
	if !identity.ValidID(id) {
		return identity.ErrNotFound
	}
	if d.Access != identity.All && (d.Person == nil || d.Person.ID != id) {
		return identity.ErrNotFound
	}
	p, err := s.Identity.Lookup(id)
	if err != nil {
		return err
	}
	if p.Role != identity.Agent {
		return identity.ErrNotFound
	}
	return nil
}

// counts reports whether u counts toward their agent's cap at now: their time has not ended, and they hold a profile
// that is neither revoked nor removed. A suspended user counts: suspending is not ending, and a resume must not take
// the agent over the cap.
func counts(u *User, now int64) bool {
	if u.Duration > 0 && u.Started > 0 && u.Started+int64(u.Duration)*86400 <= now {
		return false
	}
	for _, p := range u.Profiles {
		if p.Status == ProfileActive {
			return true
		}
	}
	return false
}

// active is how many of the agent's users count toward their cap now. A user whose file cannot be read stops it: it
// cannot be told whether that user is the agent's.
func (s *Store) active(agent string) (int, error) {
	all, damaged, err := s.all()
	if err != nil {
		return 0, err
	}
	if len(damaged) > 0 {
		_, err := s.readUser(damaged[0])
		return 0, err
	}
	now, n := s.now(), 0
	for _, u := range all {
		if u.Owner == agent && counts(u, now) {
			n++
		}
	}
	return n, nil
}

// view is the agent's credit in f.
func (s *Store) view(f *creditFile, agent string) (CreditView, error) {
	v := CreditView{Agent: agent, Balance: f.balance(agent), Plans: []string{}}
	if t := f.terms(agent); t != nil {
		v.Plans = append(v.Plans, t.Plans...)
		if t.Cap != nil {
			c := *t.Cap
			v.Cap = &c
		}
	}
	var err error
	v.ActiveUsers, err = s.active(agent)
	return v, err
}

// CreditGet is the verb agents.credit_get. It runs under the users' lock, so a sale that stopped is repaired before a
// balance is shown.
func (s *Store) CreditGet(req identity.Request, agent string) (CreditView, error) {
	var out CreditView
	err := s.creditTx(req, "agents.credit_get", func(d identity.Decision, f *creditFile) (bool, error) {
		if err := s.agent(d, agent); err != nil {
			return false, err
		}
		var err error
		out, err = s.view(f, agent)
		return false, err
	})
	return out, err
}

// The sizes of a page of agents.credit_ledger.
const (
	DefaultLedgerPerPage = 50
	MaxLedgerPerPage     = 500
)

// CreditLedger is the verb agents.credit_ledger: the agent's entries, the latest first, a page of them.
func (s *Store) CreditLedger(req identity.Request, agent string, page, perPage int) (LedgerPage, error) {
	var out LedgerPage
	if page == 0 {
		page = 1
	}
	if perPage == 0 {
		perPage = DefaultLedgerPerPage
	}
	if page < 1 || perPage < 1 || perPage > MaxLedgerPerPage {
		return out, fmt.Errorf("%w: a page counts from 1, with 1 to %d entries", identity.ErrInvalid, MaxLedgerPerPage)
	}
	err := s.creditTx(req, "agents.credit_ledger", func(d identity.Decision, f *creditFile) (bool, error) {
		if err := s.agent(d, agent); err != nil {
			return false, err
		}
		var mine []Entry
		for i := len(f.Entries) - 1; i >= 0; i-- {
			if f.Entries[i].Agent == agent {
				mine = append(mine, f.Entries[i])
			}
		}
		out.Total, out.Page = len(mine), page
		out.Pages = (len(mine) + perPage - 1) / perPage
		from := min((page-1)*perPage, len(mine))
		out.Entries = append([]Entry{}, mine[from:min(from+perPage, len(mine))]...)
		return false, nil
	})
	return out, err
}

// CreditAdd is the verb agents.credit_add: units added to the agent's balance, by root, the owner, or sales after a
// payment. Sales gives the order ID of the payment, which the entry keeps for ever: the same order again adds nothing
// and answers the entry already there, also after a restart or a restore; with another agent or other units it is
// ErrOrderUsed. Nobody else gives an order.
func (s *Store) CreditAdd(req identity.Request, agent string, units int, order string) (Entry, CreditView, error) {
	var entry Entry
	var out CreditView
	if units < 1 || units > MaxUnits {
		return entry, out, fmt.Errorf("%w: units are 1 to %d", identity.ErrInvalid, MaxUnits)
	}
	err := s.creditTx(req, "agents.credit_add", func(d identity.Decision, f *creditFile) (bool, error) {
		if err := s.agent(d, agent); err != nil {
			return false, err
		}
		by := ByRoot
		switch {
		case d.Role == identity.Sales:
			if !ValidOrder(order) {
				return false, fmt.Errorf("%w: sales adds units with the order ID of the payment as its request_id", identity.ErrInvalid)
			}
			by = BySales
		case order != "":
			return false, fmt.Errorf("%w: only sales adds units for an order", identity.ErrInvalid)
		case d.Person != nil:
			by = d.Person.ID
		}
		changed := false
		if order != "" {
			for _, e := range f.Entries {
				if e.Order != order {
					continue
				}
				if e.Agent != agent || e.Units != units {
					return false, fmt.Errorf("%w: the order %s was credited already, with other values", ErrOrderUsed, order)
				}
				entry = e
			}
		}
		if entry.ID == "" {
			var err error
			if entry, err = s.newEntry(f, Entry{Agent: agent, Kind: KindAdded, Units: units, By: by, Order: order}); err != nil {
				return false, err
			}
			changed = true
		}
		var err error
		out, err = s.view(f, agent)
		return changed, err
	})
	return entry, out, err
}

// terms are the agent's terms in f, made when they have none yet; each change raises their version.
func (f *creditFile) termsFor(agent string) *Terms {
	if t := f.terms(agent); t != nil {
		return t
	}
	f.Agents = append(f.Agents, Terms{Agent: agent, Plans: []string{}})
	sort.Slice(f.Agents, func(i, j int) bool { return f.Agents[i].Agent < f.Agents[j].Agent })
	return f.terms(agent)
}

// SetCap is the verb agents.set_cap: the most active users the agent may have, or none for nil. A cap lowered below
// what is active refuses new sales and ends nobody.
func (s *Store) SetCap(req identity.Request, agent string, limit *int) (CreditView, error) {
	var out CreditView
	if limit != nil && (*limit < 0 || *limit > MaxCap) {
		return out, fmt.Errorf("%w: a cap is 0 to %d users", identity.ErrInvalid, MaxCap)
	}
	err := s.creditTx(req, "agents.set_cap", func(d identity.Decision, f *creditFile) (bool, error) {
		if err := s.agent(d, agent); err != nil {
			return false, err
		}
		t := f.termsFor(agent)
		t.Cap = nil
		if limit != nil {
			c := *limit
			t.Cap = &c
		}
		t.Version++
		var err error
		out, err = s.view(f, agent)
		return true, err
	})
	return out, err
}

// SetPlans is the verb agents.set_plans: the plans, base and add-on, the agent may sell, in place of those before.
// Each must be there and have a cost.
func (s *Store) SetPlans(req identity.Request, agent string, plans []string) (CreditView, error) {
	var out CreditView
	if len(plans) > MaxAgentPlans {
		return out, fmt.Errorf("%w: at most %d plans", identity.ErrInvalid, MaxAgentPlans)
	}
	set := map[string]bool{}
	for _, p := range plans {
		if !ValidID(p) {
			return out, fmt.Errorf("%w: %q is not a plan's ID", identity.ErrInvalid, p)
		}
		set[p] = true
	}
	list := make([]string, 0, len(set))
	for p := range set {
		list = append(list, p)
	}
	sort.Strings(list)
	err := s.creditTx(req, "agents.set_plans", func(d identity.Decision, f *creditFile) (bool, error) {
		if err := s.agent(d, agent); err != nil {
			return false, err
		}
		pf, err := s.loadPlans()
		if err != nil {
			return false, err
		}
		for _, p := range list {
			if pf.find(p) == nil {
				return false, fmt.Errorf("%w: there is no plan %s", identity.ErrInvalid, p)
			}
			if f.cost(p) == 0 {
				return false, fmt.Errorf("%w: the plan %s has no cost, so no agent can sell it", identity.ErrInvalid, p)
			}
		}
		t := f.termsFor(agent)
		t.Plans = list
		t.Version++
		out, err = s.view(f, agent)
		return true, err
	})
	return out, err
}

// opened reports whether the plan is opened for the agent in f.
func (f *creditFile) opened(agent, plan string) bool {
	if t := f.terms(agent); t != nil {
		for _, p := range t.Plans {
			if p == plan {
				return true
			}
		}
	}
	return false
}

// charge is the cost an agent pays for plan, of kind, on the user u, checked under the users' lock against f: the plan
// is there, of that kind, opened for the agent, with a cost; the balance covers it; and, when counted is true, one
// more active user is within the agent's cap. It returns the taken entry, not yet in f: commit puts it there.
func (s *Store) charge(f *creditFile, agent string, u *User, plan, kind string, counted bool) (Entry, error) {
	pf, err := s.loadPlans()
	if err != nil {
		return Entry{}, err
	}
	p := pf.find(plan)
	if p == nil || !f.opened(agent, plan) {
		return Entry{}, fmt.Errorf("%w: no such plan is opened for this agent", identity.ErrNotFound)
	}
	if p.Kind != kind {
		return Entry{}, fmt.Errorf("%w: the plan is not a %s plan", identity.ErrInvalid, kind)
	}
	cost := f.cost(plan)
	if cost < 1 {
		return Entry{}, fmt.Errorf("%w: the plan has no cost, so no agent can sell it", identity.ErrInvalid)
	}
	if counted {
		if t := f.terms(agent); t != nil && t.Cap != nil {
			n, err := s.active(agent)
			if err != nil {
				return Entry{}, err
			}
			if n >= *t.Cap {
				return Entry{}, fmt.Errorf("%w: %d active users, and the cap is %d", ErrCapReached, n, *t.Cap)
			}
		}
	}
	if have := f.balance(agent); have < cost {
		return Entry{}, fmt.Errorf("%w: the plan costs %d units, and the balance is %d", ErrInsufficientCredit, cost, have)
	}
	return Entry{Agent: agent, Kind: KindTaken, Units: cost, By: agent, Plan: plan, User: u.ID}, nil
}

// commit writes what an agent paid for, in the one order a stop in between can be repaired from: the taken entry,
// marked pending, which names the user and the version it has once written, then the user, by write. Called under the
// users' lock, with u as it is to be written.
func (s *Store) commit(f *creditFile, e Entry, u *User, write func() error) (Entry, error) {
	e.Version = u.Version
	e, err := s.newEntry(f, e)
	if err != nil {
		return Entry{}, err
	}
	f.Pending = e.ID
	if err := s.saveCredit(f); err != nil {
		return Entry{}, err
	}
	return e, write()
}

// Renewal is the charge of a renewal by an agent, for G10's users.renew, which calls RenewCharge under the users' lock.
type Renewal struct {
	s     *Store
	f     *creditFile
	entry *Entry
}

// RenewCharge is the one function G10's users.renew calls for its cost: under the users' lock, once it has read the
// user u the decision reaches and before it changes them. For an agent, the renewal is from plan, a base plan opened
// for them, and costs its cost; a user whose time has ended counts again once renewed, so the cap is checked for them.
// Anyone else pays nothing, and plan may be "". A refusal changes nothing. Commit then writes the entry and the user.
func (s *Store) RenewCharge(d identity.Decision, u *User, plan string) (*Renewal, error) {
	r := &Renewal{s: s}
	if d.Role != identity.Agent {
		return r, nil
	}
	if d.Person == nil || u.Owner != d.Person.ID {
		return nil, identity.ErrNotFound
	}
	f, err := s.loadCredit()
	if err != nil {
		return nil, err
	}
	if _, err := s.repair(f); err != nil {
		return nil, err
	}
	e, err := s.charge(f, d.Person.ID, u, plan, Base, !counts(u, s.now()))
	if err != nil {
		return nil, err
	}
	r.f, r.entry = f, &e
	return r, nil
}

// Commit writes the renewed user u, after the taken entry when an agent pays: what RenewCharge checked, written in
// the order a stop in between is repaired from. It returns the entry, nil when nobody paid.
func (r *Renewal) Commit(u *User) (*Entry, error) {
	if r.entry == nil {
		return nil, r.s.writeUser(u)
	}
	e, err := r.s.commit(r.f, *r.entry, u, func() error { return r.s.writeUser(u) })
	if err != nil && e.ID == "" {
		return nil, err
	}
	return &e, err
}

// errNoCost is a cost out of range.
var errNoCost = errors.New("a cost is 0, for none, to 1,000,000 units")
