package users

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/ledger"
)

// selling is a migrated fixture with a base plan and an add-on, each with a cost, both opened for the agent, and
// units added for them.
type selling struct {
	*fixture
	base, addon Plan
}

func intp(n int) *int { return &n }

func newSelling(t *testing.T, units int) *selling {
	t.Helper()
	f := migrated(t)
	sl := &selling{fixture: f}
	var err error
	if sl.base, err = f.store.CreatePlan(root, PlanValues{Name: "Monthly", Kind: Base, Volume: 50, Duration: 30,
		Reset: ResetNever, Start: StartFirst, Profiles: 1, Cost: intp(10)}); err != nil {
		t.Fatal(err)
	}
	if sl.addon, err = f.store.CreatePlan(root, PlanValues{Name: "More", Kind: Addon, Volume: 5, Cost: intp(3)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.SetPlans(root, agentID, []string{sl.base.ID, sl.addon.ID}); err != nil {
		t.Fatal(err)
	}
	if units > 0 {
		if _, _, err := f.store.CreditAdd(root, agentID, units, ""); err != nil {
			t.Fatal(err)
		}
	}
	return sl
}

// userOf is a new user of the agent, with one active profile, made by root.
func (sl *selling) userOf(t *testing.T, agent string) *User {
	t.Helper()
	v, err := sl.store.Create(root, NewUser{Name: "u", Owner: agent, Profiles: []NewProfile{{ID: cn(t)}}})
	if err != nil {
		t.Fatal(err)
	}
	u, err := sl.store.readUser(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (sl *selling) balance(t *testing.T, agent string) int {
	t.Helper()
	c, err := sl.store.CreditGet(root, agent)
	if err != nil {
		t.Fatal(err)
	}
	return c.Balance
}

// decision is the check's answer for the person on the panel, as a verb of G10 would have it under the lock.
func (sl *selling) decision(t *testing.T, person string) identity.Decision {
	t.Helper()
	d, err := sl.store.Identity.Check(panel(person), "users.get")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// renew is a renewal of u by the decision's person, as G10's users.renew will run it: under the users' lock, the
// user read again, RenewCharge, the change, Commit.
func (sl *selling) renew(d identity.Decision, id, plan string) (*Entry, error) {
	unlock, err := lock(sl.store.lockPath())
	if err != nil {
		return nil, err
	}
	defer unlock()
	u, err := sl.store.readUser(id)
	if err != nil {
		return nil, err
	}
	r, err := sl.store.RenewCharge(d, u, plan)
	if err != nil {
		return nil, err
	}
	changed(u)
	return r.Commit(u)
}

func TestTheCreditVerbs(t *testing.T) {
	sl := newSelling(t, 0)
	s := sl.store
	if _, _, err := s.CreditAdd(panel(ownerID), agentID, 100, ""); err != nil {
		t.Fatal(err)
	}
	e, c, err := s.CreditAdd(sales, agentID, 40, "order-1")
	if err != nil || e.By != BySales || e.Order != "order-1" || c.Balance != 140 {
		t.Fatalf("sales: %+v %+v %v", e, c, err)
	}
	// The same payment again adds nothing and answers the entry already there.
	again, c, err := s.CreditAdd(sales, agentID, 40, "order-1")
	if err != nil || again.ID != e.ID || c.Balance != 140 {
		t.Errorf("the same order again: %+v %+v %v", again, c, err)
	}
	if _, _, err := s.CreditAdd(sales, agentID, 41, "order-1"); !errors.Is(err, ErrOrderUsed) {
		t.Errorf("the same order with other units: %v", err)
	}
	if _, _, err := s.CreditAdd(sales, otherAgent, 40, "order-1"); !errors.Is(err, ErrOrderUsed) {
		t.Errorf("the same order for another agent: %v", err)
	}
	for _, c := range []struct {
		name  string
		req   identity.Request
		units int
		order string
		want  error
	}{
		{"sales without an order", sales, 5, "", identity.ErrInvalid},
		{"an owner with an order", panel(ownerID), 5, "order-2", identity.ErrInvalid},
		{"no units", root, 0, "", identity.ErrInvalid},
		{"too many units", root, MaxUnits + 1, "", identity.ErrInvalid},
		{"an operator", panel(operatorID), 5, "", identity.ErrForbidden},
		{"the agent themself", panel(agentID), 5, "", identity.ErrForbidden},
	} {
		if _, _, err := s.CreditAdd(c.req, agentID, c.units, c.order); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	// Only an agent has credit, and an agent reaches only their own: any other is not_found (H5).
	for _, c := range []struct {
		name, by, agent string
		want            error
	}{
		{"the agent's own", agentID, agentID, nil},
		{"the owner", ownerID, agentID, nil},
		{"an operator", operatorID, agentID, nil},
		{"another agent's", otherAgent, agentID, identity.ErrNotFound},
		{"a buyer, as an agent", ownerID, buyerID, identity.ErrNotFound},
		{"no such person", ownerID, strings.Repeat("9", 32), identity.ErrNotFound},
		{"not an ID", ownerID, "x", identity.ErrNotFound},
		{"a viewer", viewerID, agentID, identity.ErrForbidden},
		{"a buyer", buyerID, agentID, identity.ErrForbidden},
	} {
		_, err := s.CreditGet(panel(c.by), c.agent)
		if !errors.Is(err, c.want) {
			t.Errorf("credit_get, %s: %v, want %v", c.name, err, c.want)
		}
		_, err = s.CreditLedger(panel(c.by), c.agent, 1, 0)
		if !errors.Is(err, c.want) {
			t.Errorf("credit_ledger, %s: %v, want %v", c.name, err, c.want)
		}
	}
	page, err := s.CreditLedger(panel(agentID), agentID, 1, 1)
	if err != nil || page.Total != 2 || page.Pages != 2 || len(page.Entries) != 1 || page.Entries[0].ID != e.ID {
		t.Errorf("the ledger, the latest first: %+v %v", page, err)
	}
	if _, err := s.CreditLedger(root, agentID, 1, MaxLedgerPerPage+1); !errors.Is(err, identity.ErrInvalid) {
		t.Errorf("a page too large: %v", err)
	}
	// The cap and the plans: the owner's only.
	c, err = s.SetCap(panel(ownerID), agentID, intp(2))
	if err != nil || c.Cap == nil || *c.Cap != 2 {
		t.Errorf("set_cap: %+v %v", c, err)
	}
	if _, err := s.SetCap(root, agentID, intp(MaxCap+1)); !errors.Is(err, identity.ErrInvalid) {
		t.Errorf("a cap too large: %v", err)
	}
	if _, err := s.SetCap(panel(operatorID), agentID, nil); !errors.Is(err, identity.ErrForbidden) {
		t.Errorf("an operator's cap: %v", err)
	}
	if c, err = s.SetCap(root, agentID, nil); err != nil || c.Cap != nil {
		t.Errorf("no cap: %+v %v", c, err)
	}
	free, err := s.CreatePlan(root, PlanValues{Name: "Free", Kind: Base, Reset: ResetNever, Start: StartFirst, Profiles: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPlans(root, agentID, []string{free.ID}); !errors.Is(err, identity.ErrInvalid) {
		t.Errorf("a plan without a cost: %v", err)
	}
	if _, err := s.SetPlans(root, agentID, []string{strings.Repeat("1", 32)}); !errors.Is(err, identity.ErrInvalid) {
		t.Errorf("a plan that is not there: %v", err)
	}
	if c, err = s.SetPlans(root, agentID, []string{sl.base.ID, sl.base.ID}); err != nil || len(c.Plans) != 1 {
		t.Errorf("a plan twice is one: %+v %v", c, err)
	}
	if c, _ := s.CreditGet(root, otherAgent); c.Balance != 0 || len(c.Plans) != 0 || c.Cap != nil {
		t.Errorf("another agent has nothing: %+v", c)
	}
}

func TestAnAgentSeesTheirPlansWithTheirCost(t *testing.T) {
	sl := newSelling(t, 0)
	s := sl.store
	hidden, err := s.CreatePlan(root, PlanValues{Name: "Yearly", Kind: Base, Reset: ResetNever, Start: StartFirst,
		Profiles: 1, Cost: intp(90)})
	if err != nil || hidden.Cost != 90 {
		t.Fatalf("%+v %v", hidden, err)
	}
	list, err := s.Plans(panel(agentID))
	if err != nil || len(list) != 2 {
		t.Fatalf("the agent's plans: %+v %v", list, err)
	}
	for _, p := range list {
		if p.ID == hidden.ID || p.Cost == 0 {
			t.Errorf("the agent sees %+v", p)
		}
	}
	if list, _ := s.Plans(panel(otherAgent)); len(list) != 0 {
		t.Errorf("another agent sees %+v", list)
	}
	if list, _ := s.Plans(panel(ownerID)); len(list) != 3 {
		t.Errorf("the owner sees %d plans", len(list))
	}
	if _, err := s.GetPlan(panel(agentID), hidden.ID); !errors.Is(err, identity.ErrNotFound) {
		t.Errorf("a plan not opened: %v", err)
	}
	if p, err := s.GetPlan(panel(agentID), sl.base.ID); err != nil || p.Cost != 10 {
		t.Errorf("an opened plan: %+v %v", p, err)
	}
	// A cost changed, left out, then removed; a plan removed takes its cost with it.
	p, err := s.UpdatePlan(root, sl.base.ID, PlanValues{Name: "Monthly", Kind: Base, Reset: ResetNever, Start: StartFirst,
		Profiles: 1, Cost: intp(12)})
	if err != nil || p.Cost != 12 {
		t.Errorf("a new cost: %+v %v", p, err)
	}
	if p, _ = s.UpdatePlan(root, sl.base.ID, PlanValues{Name: "Monthly 2", Kind: Base, Reset: ResetNever,
		Start: StartFirst, Profiles: 1}); p.Cost != 12 {
		t.Errorf("a cost left out stays: %+v", p)
	}
	if _, err := s.UpdatePlan(root, sl.base.ID, PlanValues{Name: "M", Kind: Base, Reset: ResetNever, Start: StartFirst,
		Profiles: 1, Cost: intp(-1)}); !errors.Is(err, identity.ErrInvalid) {
		t.Errorf("a negative cost: %v", err)
	}
	if err := s.RemovePlan(root, hidden.ID); err != nil {
		t.Fatal(err)
	}
	if f, _ := s.loadCredit(); f.cost(hidden.ID) != 0 {
		t.Errorf("a removed plan's cost stays")
	}
	// plans.json keeps its format: the cost is in the credit only.
	data, err := os.ReadFile(filepath.Join(s.Dir, "plans.json"))
	if err != nil || strings.Contains(string(data), "cost") || ParsePlans(data) != nil {
		t.Errorf("plans.json: %s %v", data, err)
	}
}

// RenewCharge is the one function G10's users.renew calls: for an agent, the base plan's cost, taken under the lock.
func TestARenewalByAnAgentCostsTheBasePlan(t *testing.T) {
	sl := newSelling(t, 25)
	s := sl.store
	u := sl.userOf(t, agentID)
	d := sl.decision(t, agentID)
	e, err := sl.renew(d, u.ID, sl.base.ID)
	if err != nil || e == nil || e.Kind != KindTaken || e.Units != 10 || e.User != u.ID || e.Plan != sl.base.ID ||
		e.By != agentID || e.Version != u.Version+1 {
		t.Fatalf("a renewal: %+v %v", e, err)
	}
	if b := sl.balance(t, agentID); b != 15 {
		t.Errorf("the balance after: %d", b)
	}
	for _, c := range []struct {
		name, by, user, plan string
		want                 error
	}{
		{"an add-on is no base plan", agentID, u.ID, sl.addon.ID, identity.ErrInvalid},
		{"a plan not opened", otherAgent, sl.userOf(t, otherAgent).ID, sl.base.ID, identity.ErrNotFound},
		{"another agent's user", otherAgent, u.ID, sl.base.ID, identity.ErrNotFound},
	} {
		if _, err := sl.renew(sl.decision(t, c.by), c.user, c.plan); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	// Short of units: nothing taken, the user unchanged.
	if _, err := sl.renew(d, u.ID, sl.base.ID); err != nil {
		t.Fatal(err)
	}
	before, _ := s.readUser(u.ID)
	if _, err := sl.renew(d, u.ID, sl.base.ID); !errors.Is(err, ErrInsufficientCredit) {
		t.Errorf("short: %v", err)
	}
	if after, _ := s.readUser(u.ID); after.Version != before.Version || sl.balance(t, agentID) != 5 {
		t.Errorf("a refused renewal changed something: %d %d", after.Version, sl.balance(t, agentID))
	}
	// The owner pays nothing.
	if e, err := sl.renew(sl.decision(t, ownerID), u.ID, ""); err != nil || e != nil {
		t.Errorf("the owner's renewal: %+v %v", e, err)
	}
	// An ended user counts again once renewed, so the cap is checked for them.
	if _, _, err := s.CreditAdd(root, agentID, 100, ""); err != nil {
		t.Fatal(err)
	}
	ended, _ := s.readUser(u.ID)
	ended.Duration, ended.Start, ended.Started = 30, StartAt, s.now()-40*86400
	if err := s.writeUser(ended); err != nil {
		t.Fatal(err)
	}
	other := sl.userOf(t, agentID)
	if _, err := s.SetCap(root, agentID, intp(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := sl.renew(d, u.ID, sl.base.ID); !errors.Is(err, ErrCapReached) {
		t.Errorf("an ended user over the cap: %v", err)
	}
	if _, err := sl.renew(d, other.ID, sl.base.ID); err != nil {
		t.Errorf("an active user within the cap: %v", err)
	}
	if c, _ := s.CreditGet(root, agentID); c.ActiveUsers != 1 {
		t.Errorf("active users: %+v", c)
	}
}

// Done when: two sales at the same moment cannot take the balance below zero. Each charge runs in a goroutine of its
// own, under the real lock of the users' store; the balance covers one.
func TestChargesAtTheSameMomentNeverGoBelowZero(t *testing.T) {
	sl := newSelling(t, 15)
	d := sl.decision(t, agentID)
	const n = 8
	ids := make([]string, n)
	for i := range ids {
		ids[i] = sl.userOf(t, agentID).ID
	}
	var wg sync.WaitGroup
	errs := make([]error, n)
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = sl.renew(d, ids[i], sl.base.ID)
		}()
	}
	close(start)
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrInsufficientCredit):
			t.Errorf("a charge: %v", err)
		}
	}
	if ok != 1 || sl.balance(t, agentID) != 5 {
		t.Errorf("%d charges went through, and the balance is %d", ok, sl.balance(t, agentID))
	}
	f, err := sl.store.loadCredit()
	if err != nil || len(f.Entries) != 2 {
		t.Errorf("the ledger: %+v %v", f, err)
	}
}

// A process stopped between taking units and writing what they paid for: the next write of the credit gives them
// back, before anything else.
func TestAStoppedChargeIsGivenBack(t *testing.T) {
	sl := newSelling(t, 30)
	s := sl.store
	u := sl.userOf(t, agentID)
	for _, c := range []struct {
		name    string
		user    string
		version uint64
		back    bool
	}{
		{"a sale whose user was never written", strings.Repeat("5", 32), 1, true},
		{"an add-on whose change was never written", u.ID, u.Version + 1, true},
		{"one that was written", u.ID, u.Version, false},
	} {
		f, err := s.loadCredit()
		if err != nil {
			t.Fatal(err)
		}
		taken, err := s.newEntry(f, Entry{Agent: agentID, Kind: KindTaken, Units: 10, By: agentID, Plan: sl.base.ID,
			User: c.user, Version: c.version})
		f.Pending = taken.ID
		if err != nil || s.saveCredit(f) != nil {
			t.Fatal(err)
		}
		before := len(f.Entries)
		got := sl.balance(t, agentID) // agents.credit_get repairs first
		f, _ = s.loadCredit()
		last := f.Entries[len(f.Entries)-1]
		if c.back != (len(f.Entries) == before+1 && last.Kind == KindReversed && last.Reverses == taken.ID) {
			t.Errorf("%s: the ledger ends %+v", c.name, last)
		}
		if c.back && got != 30 || !c.back && got != 20 {
			t.Errorf("%s: the balance is %d", c.name, got)
		}
	}
	// A user whose file cannot be read is damage, not a missing user: nothing is reversed, and the work stops.
	// The mark of a charge found written goes with the next write of the credit.
	if _, _, err := s.CreditAdd(root, agentID, 1, ""); err != nil {
		t.Fatal(err)
	}
	f, _ := s.loadCredit()
	if f.Pending != "" {
		t.Errorf("a pending mark stayed after its charge was settled: %s", f.Pending)
	}
	e, err := s.newEntry(f, Entry{Agent: agentID, Kind: KindTaken, Units: 1, By: agentID, Plan: sl.base.ID,
		User: u.ID, Version: u.Version + 5})
	f.Pending = e.ID
	if err != nil || s.saveCredit(f) != nil {
		t.Fatal(err)
	}
	writeFile(t, s.userPath(u.ID), "{not json")
	if _, err := s.CreditGet(root, agentID); !errors.Is(err, ledger.ErrDamaged) {
		t.Errorf("a damaged user: %v", err)
	}
	if g, _ := s.loadCredit(); len(g.Entries) != len(f.Entries) {
		t.Errorf("a reversal was written for a damaged user")
	}
}

// G5's store layer: a credit file that cannot be read stops every verb, and is never replaced.
func TestADamagedCreditIsLeftAsItWas(t *testing.T) {
	sl := newSelling(t, 10)
	s := sl.store
	writeFile(t, s.CreditPath(), `{"format": 1, "agents": [], "costs": [], "entries": [], "extra": 1}`+"\n")
	want, _ := os.ReadFile(s.CreditPath())
	for name, err := range map[string]error{
		"credit_get": func() error { _, err := s.CreditGet(root, agentID); return err }(),
		"credit_add": func() error { _, _, err := s.CreditAdd(root, agentID, 1, ""); return err }(),
		"set_cap":    func() error { _, err := s.SetCap(root, agentID, nil); return err }(),
		"plans.list": func() error { _, err := s.Plans(root); return err }(),
		"plans.create": func() error {
			_, err := s.CreatePlan(root, PlanValues{Name: "X", Kind: Addon, Volume: 1})
			return err
		}(),
	} {
		if !errors.Is(err, ledger.ErrDamaged) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got, _ := os.ReadFile(s.CreditPath()); string(got) != string(want) {
		t.Errorf("the damaged file was written: %s", got)
	}
	if list, _ := s.loadPlans(); len(list.Plans) != 2 {
		t.Errorf("a plan was made with a credit that cannot be read")
	}
}

func TestTheCreditIsReadStrictly(t *testing.T) {
	entry := func(fields string) string {
		return `{"format": 1, "agents": [], "costs": [], "entries": [` + fields + `]}`
	}
	id := func(n int) string { return fmt.Sprintf("%032x", n) }
	added := fmt.Sprintf(`{"id": %q, "time": 1, "agent": %q, "kind": "added", "units": 5, "by": "root"}`, id(1), agentID)
	taken := fmt.Sprintf(`{"id": %q, "time": 1, "agent": %q, "kind": "taken", "units": 5, "by": %q, "plan": %q, `+
		`"user": %q, "version": 1}`, id(2), agentID, agentID, id(9), id(8))
	reversed := func(n int, of string, units int) string {
		return fmt.Sprintf(`{"id": %q, "time": 1, "agent": %q, "kind": "reversed", "units": %d, "by": "root", `+
			`"reverses": %q}`, id(n), agentID, units, of)
	}
	if err := ParseCredit([]byte(entry(added + "," + taken + "," + reversed(3, id(2), 5)))); err != nil {
		t.Errorf("a good ledger: %v", err)
	}
	for name, doc := range map[string]string{
		"an unknown key":              `{"format": 1, "agents": [], "costs": [], "entries": [], "x": 1}`,
		"a key twice":                 `{"format": 1, "format": 1, "agents": [], "costs": [], "entries": []}`,
		"another format":              `{"format": 2, "agents": [], "costs": [], "entries": []}`,
		"no list":                     `{"format": 1, "agents": [], "costs": []}`,
		"an ID twice":                 entry(added + "," + added),
		"a reversal of nothing":       entry(reversed(3, id(2), 5)),
		"a reversal of other units":   entry(taken + "," + reversed(3, id(2), 4)),
		"a reversal twice":            entry(taken + "," + reversed(3, id(2), 5) + "," + reversed(4, id(2), 5)),
		"an order the owner gave":     entry(strings.Replace(added, `"by": "root"`, `"by": "root", "order": "o-1"`, 1)),
		"sales without an order":      entry(strings.Replace(added, `"by": "root"`, `"by": "sales"`, 1)),
		"taken without its user":      entry(strings.Replace(taken, `"user"`, `"other"`, 1)),
		"no units":                    entry(strings.Replace(added, `"units": 5`, `"units": 0`, 1)),
		"a cost of nothing":           `{"format": 1, "agents": [], "costs": [{"plan": "` + id(9) + `", "units": 0}], "entries": []}`,
		"an agent twice":              `{"format": 1, "agents": [{"agent": "` + agentID + `", "plans": [], "version": 1}, {"agent": "` + agentID + `", "plans": [], "version": 1}], "costs": [], "entries": []}`,
		"a cap below zero":            `{"format": 1, "agents": [{"agent": "` + agentID + `", "cap": -1, "plans": [], "version": 1}], "costs": [], "entries": []}`,
		"two orders that are the one": entry(strings.Replace(added, `"by": "root"`, `"by": "sales", "order": "o-1"`, 1) + "," + strings.Replace(strings.Replace(added, id(1), id(5), 1), `"by": "root"`, `"by": "sales", "order": "o-1"`, 1)),
	} {
		if ParseCredit([]byte(doc)) == nil {
			t.Errorf("%s: read", name)
		}
	}
}

// A restore merges the backup's credit: entries by ID, an order credited on either side once, the terms with the
// higher version, the costs this server has.
// A taken entry that is not pending is never given back, wherever it is in the ledger: one a restore brought back,
// whose user comes later in the same restore or stays at this server's lower version, is history, not a stopped charge.
func TestATakenEntryFromABackupIsNotGivenBack(t *testing.T) {
	sl := newSelling(t, 50)
	s := sl.store
	theirs, err := s.loadCredit()
	if err != nil {
		t.Fatal(err)
	}
	// The backup's last entry: a sale of a user this server does not have yet, still pending there.
	sold, err := s.newEntry(theirs, Entry{Agent: agentID, Kind: KindTaken, Units: 10, By: agentID, Plan: sl.base.ID,
		User: strings.Repeat("6", 32), Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	theirs.Pending = sold.ID
	backup := filepath.Join(t.TempDir(), "credit")
	if err := (&Store{Dir: filepath.Join(filepath.Dir(backup), "users"), Credit: backup}).saveCredit(theirs); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeCredit(backup); err != nil {
		t.Fatal(err)
	}
	for range 2 { // each read repairs first
		if got := sl.balance(t, agentID); got != 40 {
			t.Errorf("the backup's sale was given back: the balance is %d", got)
		}
	}
	f, _ := s.loadCredit()
	if f.Pending != "" || f.Entries[len(f.Entries)-1].ID != sold.ID {
		t.Errorf("after the merge: pending %q, the last entry %+v", f.Pending, f.Entries[len(f.Entries)-1])
	}
	// This server's own stopped charge stays its own to repair, after a merge too.
	mine, err := s.newEntry(f, Entry{Agent: agentID, Kind: KindTaken, Units: 5, By: agentID, Plan: sl.base.ID,
		User: strings.Repeat("7", 32), Version: 1})
	f.Pending = mine.ID
	if err != nil || s.saveCredit(f) != nil {
		t.Fatal(err)
	}
	if err := s.MergeCredit(backup); err != nil {
		t.Fatal(err)
	}
	if got := sl.balance(t, agentID); got != 40 {
		t.Errorf("this server's stopped charge: the balance is %d", got)
	}
	// A pending mark must name a taken entry that was not given back.
	f, _ = s.loadCredit()
	f.Pending = f.Entries[0].ID
	data, _ := json.Marshal(f)
	if err := ParseCredit(data); err == nil {
		t.Errorf("a pending mark on an entry that is not taken was read")
	}
}

func TestARestoreMergesTheCredit(t *testing.T) {
	sl := newSelling(t, 50)
	s := sl.store
	theirs, err := s.loadCredit()
	if err != nil {
		t.Fatal(err)
	}
	// After the backup: a payment here, and the cap raised here.
	if _, _, err := s.CreditAdd(sales, agentID, 7, "order-here"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCap(root, agentID, intp(9)); err != nil {
		t.Fatal(err)
	}
	// Only the backup has: an owner's units, and the same payment under another entry.
	if _, err := s.newEntry(theirs, Entry{Agent: otherAgent, Kind: KindAdded, Units: 4, By: ownerID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.newEntry(theirs, Entry{Agent: agentID, Kind: KindAdded, Units: 7, By: BySales, Order: "order-here"}); err != nil {
		t.Fatal(err)
	}
	theirs.setCost(strings.Repeat("7", 32), 5)
	theirs.setCost(sl.base.ID, 99)
	backup := filepath.Join(t.TempDir(), "credit")
	if err := (&Store{Dir: filepath.Join(filepath.Dir(backup), "users"), Credit: backup}).saveCredit(theirs); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.MergeCredit(backup); err != nil {
			t.Fatal(err)
		}
		if a, o := sl.balance(t, agentID), sl.balance(t, otherAgent); a != 57 || o != 4 {
			t.Errorf("balances after the merge: %d %d", a, o)
		}
	}
	got, _ := s.loadCredit()
	if c := got.terms(agentID); c == nil || c.Cap == nil || *c.Cap != 9 {
		t.Errorf("the terms with the higher version: %+v", c)
	}
	if got.cost(sl.base.ID) != 10 || got.cost(strings.Repeat("7", 32)) != 5 {
		t.Errorf("the costs: %+v", got.Costs)
	}
	writeFile(t, backup, "{")
	if err := s.MergeCredit(backup); !errors.Is(err, ledger.ErrDamaged) {
		t.Errorf("a damaged backup: %v", err)
	}
	if after, _ := s.loadCredit(); len(after.Entries) != len(got.Entries) {
		t.Errorf("a damaged backup changed the credit")
	}
}

func TestTheCreditCommands(t *testing.T) {
	f := migrated(t)
	rc, out, errText := call(f, "plan-create", "--name", "Monthly", "--kind", "base", "--days", "30", "--cost", "10")
	fields := strings.Split(strings.SplitN(out, "\n", 2)[0], "\t")
	if rc != 0 || len(fields) < 2 || !strings.Contains(out, "\ncost\t"+fields[1]+"\t10\n") {
		t.Fatalf("plan-create: %d %q %q", rc, out, errText)
	}
	plan := fields[1]
	if rc, out, _ := call(f, "set-plans", "--agent", agentID, "--plans", plan); rc != 0 ||
		out != "credit\t"+agentID+"\t0\t-\t0\nplan\t"+plan+"\n" {
		t.Errorf("set-plans: %d %q", rc, out)
	}
	if rc, out, _ := call(f, "credit-add", "--agent", agentID, "--units", "25"); rc != 0 ||
		!strings.HasPrefix(out, "entry\t") || !strings.Contains(out, "\tadded\t25\troot\t-\t-\t-\ncredit\t"+agentID+"\t25\t") {
		t.Errorf("credit-add: %d %q", rc, out)
	}
	if rc, out, _ := call(f, "set-cap", "--agent", agentID, "--cap", "3"); rc != 0 || !strings.HasPrefix(out, "credit\t"+agentID+"\t25\t3\t0\n") {
		t.Errorf("set-cap: %d %q", rc, out)
	}
	if rc, out, _ := call(f, "credit-ledger", "--agent", agentID); rc != 0 || !strings.HasSuffix(out, "page\t1\t1\t1\n") {
		t.Errorf("credit-ledger: %d %q", rc, out)
	}
	if rc, _, errText := call(f, "credit-get", "--agent", buyerID); rc != 4 || !strings.HasPrefix(errText, "REFUSED: not_found") {
		t.Errorf("a buyer's credit: %d %q", rc, errText)
	}
	if rc, _, _ := call(f, "credit-add", "--agent", agentID, "--units", "-1"); rc != 4 {
		t.Errorf("negative units: %d", rc)
	}
}
