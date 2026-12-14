package users

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/ledger"
)

// sell is the agent's users.create of a user with one profile from plan.
func (sl *selling) sell(agent, plan string) (UserView, error) {
	return sl.store.Create(panel(agent), NewUser{Name: "sold", Plan: plan, Profiles: []NewProfile{{ID: cnOf()}}})
}

// cnOf is cn for a goroutine, which may not call t.Fatal.
func cnOf() string {
	id, err := ledger.NewID(func(string) bool { return false })
	if err != nil {
		panic(err)
	}
	return id
}

// userFiles is how many users' files the store holds.
func userFiles(t *testing.T, s *Store) int {
	t.Helper()
	ids, err := s.userIDs()
	if err != nil {
		t.Fatal(err)
	}
	return len(ids)
}

func TestAnAgentSellsTheirOwnUser(t *testing.T) {
	sl := newSelling(t, 30)
	s := sl.store
	sold, err := s.Create(panel(agentID), NewUser{Name: "Sara", Plan: sl.base.ID, Profiles: []NewProfile{{ID: cn(t), Name: "Phone"}}})
	if err != nil {
		t.Fatal(err)
	}
	if sold.Owner != agentID || sold.Plan != sl.base.ID || sold.Volume != 50 || sold.Duration != 30 || len(sold.Profiles) != 1 ||
		sold.Profiles[0].Name != "Phone" {
		t.Errorf("the user sold: %+v", sold)
	}
	if got := sl.balance(t, agentID); got != 20 {
		t.Errorf("the balance after a sale of 10: %d", got)
	}
	f, _ := s.loadCredit()
	e := f.Entries[len(f.Entries)-1]
	if e.Kind != KindTaken || e.Units != 10 || e.By != agentID || e.Plan != sl.base.ID || e.User != sold.ID || e.Version != 1 {
		t.Errorf("the entry of the sale: %+v", e)
	}
	// The owner's naming the agent as the owner is the same; the owner pays nothing (the owner's side).
	made, err := s.Create(panel(ownerID), NewUser{Name: "Gift", Owner: agentID, Plan: sl.base.ID, Profiles: []NewProfile{{ID: cn(t)}}})
	if err != nil || made.Owner != agentID {
		t.Fatalf("the owner's user for the agent: %+v %v", made, err)
	}
	if got := sl.balance(t, agentID); got != 20 {
		t.Errorf("the owner's user took units: %d", got)
	}
	// The agent names themselves as the owner: the same sale.
	if _, err := s.Create(panel(agentID), NewUser{Name: "Self", Owner: agentID, Plan: sl.base.ID,
		Profiles: []NewProfile{{ID: cn(t)}}}); err != nil {
		t.Errorf("an agent naming themselves: %v", err)
	}
	// The agent reads their own; another agent's user stays not_found to them (H5).
	if _, err := s.Get(panel(agentID), sold.ID); err != nil {
		t.Errorf("the agent's own user: %v", err)
	}
	if _, err := s.Get(panel(otherAgent), sold.ID); !errors.Is(err, identity.ErrNotFound) {
		t.Errorf("another agent's user: %v", err)
	}
}

// Every refusal of a sale writes nothing: no user, no index, no entry.
func TestARefusedSaleChangesNothing(t *testing.T) {
	sl := newSelling(t, 15)
	s := sl.store
	closed, err := s.CreatePlan(root, PlanValues{Name: "Closed", Kind: Base, Volume: 1, Reset: ResetNever,
		Start: StartFirst, Profiles: 1, Cost: intp(1)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCap(root, agentID, intp(1)); err != nil {
		t.Fatal(err)
	}
	sl.userOf(t, agentID) // one active user, the cap's one
	full := func() {
		if _, err := s.SetCap(root, agentID, intp(1)); err != nil {
			t.Fatal(err)
		}
	}
	free := func() {
		if _, err := s.SetCap(root, agentID, nil); err != nil {
			t.Fatal(err)
		}
	}
	vol := uint64(5)
	for _, c := range []struct {
		name   string
		before func()
		in     NewUser
		want   error
	}{
		{"the cap full", full, NewUser{Name: "a", Plan: sl.base.ID}, ErrCapReached},
		{"a plan not opened", free, NewUser{Name: "a", Plan: closed.ID}, identity.ErrNotFound},
		{"a plan that is not there", free, NewUser{Name: "a", Plan: strings.Repeat("9", 32)}, identity.ErrNotFound},
		{"an add-on", free, NewUser{Name: "a", Plan: sl.addon.ID}, identity.ErrInvalid},
		{"no plan", free, NewUser{Name: "a"}, identity.ErrInvalid},
		{"a value of their own", free, NewUser{Name: "a", Plan: sl.base.ID, Volume: &vol}, identity.ErrInvalid},
		{"a start of their own", free, NewUser{Name: "a", Plan: sl.base.ID, Start: StartCreated}, identity.ErrInvalid},
		{"another agent's user", free, NewUser{Name: "a", Plan: sl.base.ID, Owner: otherAgent}, identity.ErrNotFound},
		{"a buyer's user", free, NewUser{Name: "a", Plan: sl.base.ID, Owner: buyerID}, identity.ErrNotFound},
	} {
		c.before()
		credit, _ := os.ReadFile(s.CreditPath())
		index, _ := os.ReadFile(filepath.Join(s.Dir, "profiles.index"))
		users := userFiles(t, s)
		if err := s.CheckCreate(panel(agentID), c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: create-check said %v, not %v", c.name, err, c.want)
		}
		c.in.Profiles = []NewProfile{{ID: cn(t)}}
		if _, err := s.Create(panel(agentID), c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: create said %v, not %v", c.name, err, c.want)
		}
		after, _ := os.ReadFile(s.CreditPath())
		afterIndex, _ := os.ReadFile(filepath.Join(s.Dir, "profiles.index"))
		if string(after) != string(credit) || string(afterIndex) != string(index) || userFiles(t, s) != users {
			t.Errorf("%s: something was written", c.name)
		}
	}
	// Short of units: 15 covers one sale of 10, not a second.
	if _, err := sl.sell(agentID, sl.base.ID); err != nil {
		t.Fatal(err)
	}
	credit, _ := os.ReadFile(s.CreditPath())
	users := userFiles(t, s)
	if err := s.CheckCreate(panel(agentID), NewUser{Name: "b", Plan: sl.base.ID}); !errors.Is(err, ErrInsufficientCredit) {
		t.Errorf("create-check short of units: %v", err)
	}
	if _, err := sl.sell(agentID, sl.base.ID); !errors.Is(err, ErrInsufficientCredit) {
		t.Errorf("a sale short of units: %v", err)
	}
	if after, _ := os.ReadFile(s.CreditPath()); string(after) != string(credit) || userFiles(t, s) != users {
		t.Errorf("a sale short of units wrote something")
	}
	if got := sl.balance(t, agentID); got != 5 {
		t.Errorf("the balance: %d", got)
	}
}

// Two sales at the same moment, against the real lock: the balance covers one, and exactly one is made.
func TestTwoSalesAtTheSameMomentNeverGoBelowZero(t *testing.T) {
	sl := newSelling(t, 15)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = sl.sell(agentID, sl.base.ID)
		}()
	}
	wg.Wait()
	made := 0
	for _, err := range errs {
		switch {
		case err == nil:
			made++
		case !errors.Is(err, ErrInsufficientCredit):
			t.Errorf("a sale: %v", err)
		}
	}
	if made != 1 {
		t.Errorf("%d sales were made", made)
	}
	if got := sl.balance(t, agentID); got != 5 {
		t.Errorf("the balance: %d", got)
	}
	if n, err := sl.store.active(agentID); err != nil || n != 1 {
		t.Errorf("the agent's users: %d %v", n, err)
	}
}

// A sale whose user was not written (a stop, a full disk) is given back by the next write of the credit, and only
// that sale: one that was written stays paid.
func TestASaleWhoseUserWasNotWrittenIsGivenBack(t *testing.T) {
	sl := newSelling(t, 30)
	s := sl.store
	sold, err := sl.sell(agentID, sl.base.ID)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := s.loadCredit()
	if f.Pending == "" {
		t.Fatal("a sale left no pending mark")
	}
	if got := sl.balance(t, agentID); got != 20 {
		t.Errorf("a sale that was written was given back: %d", got)
	}
	// The user's file is gone, as if the sale stopped before it: the next write gives the units back.
	if _, err := sl.sell(agentID, sl.base.ID); err != nil {
		t.Fatal(err)
	}
	f, _ = s.loadCredit()
	stopped := f.Pending
	user := f.entry(stopped).User
	if err := os.Remove(s.userPath(user)); err != nil {
		t.Fatal(err)
	}
	if got := sl.balance(t, agentID); got != 20 {
		t.Errorf("the stopped sale was not given back: %d", got)
	}
	f, _ = s.loadCredit()
	if last := f.Entries[len(f.Entries)-1]; last.Kind != KindReversed || last.Reverses != stopped || f.Pending != "" {
		t.Errorf("the ledger ends %+v, pending %q", last, f.Pending)
	}
	if _, err := s.Get(root, sold.ID); err != nil {
		t.Errorf("the first sale's user: %v", err)
	}
}

// darban-core users create and create-check run for the caller the machine interface gives.
func TestASaleThroughTheCommandLine(t *testing.T) {
	sl := newSelling(t, 10)
	f := sl.fixture
	id := cn(t)
	writeFile(t, filepath.Join(f.ledger, id), "ca_id="+caID+"\nname=Sara\n")
	caller := "panel:" + agentID
	if rc, out, errText := call(f, "create-check", "--name", "Sara", "--plan", sl.base.ID, "--caller", caller,
		"--profile-name", "Phone"); rc != 0 || out != "" {
		t.Fatalf("create-check: %d %q %q", rc, out, errText)
	}
	rc, out, errText := call(f, "create", "--name", "Sara", "--plan", sl.base.ID, "--caller", caller, "--profile", id,
		"--ledger", f.ledger, "--profile-name", "Phone")
	user, ok := strings.CutPrefix(strings.TrimSuffix(out, "\n"), "user\t")
	if rc != 0 || !ok {
		t.Fatalf("create: %d %q %q", rc, out, errText)
	}
	if u, err := f.store.Get(root, user); err != nil || u.Owner != agentID || u.Profiles[0].Name != "Phone" {
		t.Errorf("the user sold: %+v %v", u, err)
	}
	rc, _, errText = call(f, "create-check", "--name", "Omid", "--plan", sl.base.ID, "--caller", caller)
	if rc != 4 || !strings.HasPrefix(errText, "REFUSED: insufficient_credit") {
		t.Errorf("short of units: %d %q", rc, errText)
	}
	rc, _, errText = call(f, "create-check", "--name", "Omid", "--plan", sl.base.ID, "--caller", "panel:"+otherAgent)
	if rc != 4 || !strings.HasPrefix(errText, "REFUSED: not_found") {
		t.Errorf("a plan not opened for the other agent: %d %q", rc, errText)
	}
	if _, err := f.store.SetCap(root, agentID, intp(1)); err != nil {
		t.Fatal(err)
	}
	rc, _, errText = call(f, "create-check", "--name", "Omid", "--plan", sl.base.ID, "--caller", caller)
	if rc != 4 || !strings.HasPrefix(errText, "REFUSED: agent_cap_reached") {
		t.Errorf("the cap full: %d %q", rc, errText)
	}
	// Sales makes a buyer's user only; a viewer makes none.
	if rc, _, errText := call(f, "create-check", "--name", "Bo", "--caller", "sales", "--owner", buyerID); rc != 0 {
		t.Errorf("sales for a buyer: %d %q", rc, errText)
	}
	if rc, _, _ := call(f, "create-check", "--name", "Bo", "--caller", "sales"); rc != 4 {
		t.Errorf("sales without a buyer: %d", rc)
	}
	if rc, _, _ := call(f, "create-check", "--name", "Bo", "--caller", "panel:"+viewerID); rc != 4 {
		t.Errorf("a viewer: %d", rc)
	}
	for _, bad := range []string{"panel", "panel:", "socket:" + agentID, "panel:" + agentID[:31], "Root"} {
		if rc, _, _ := call(f, "create-check", "--name", "Bo", "--caller", bad); rc != 2 {
			t.Errorf("--caller %q: %d", bad, rc)
		}
	}
	if rc, _, _ := call(f, "create-check", "--name", "Bo", "--profile-name", "a\nb"); rc != 4 {
		t.Errorf("a profile name with a line break: %d", rc)
	}
}
