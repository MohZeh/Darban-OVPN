package users

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
)

func TestAnAgentPutsAnAddonOnTheirOwnUser(t *testing.T) {
	sl := newSelling(t, 30)
	s := sl.store
	sold, err := sl.sell(agentID, sl.base.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, paid, err := s.Addon(panel(agentID), sold.ID, sl.addon.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Volume != 55 || got.Duration != 30 || got.Version != sold.Version+1 {
		t.Errorf("the user after the add-on: %+v", got)
	}
	if paid == nil || paid.Kind != KindTaken || paid.Units != 3 || paid.Plan != sl.addon.ID || paid.User != sold.ID ||
		paid.Version != got.Version {
		t.Errorf("the entry: %+v", paid)
	}
	if b := sl.balance(t, agentID); b != 17 {
		t.Errorf("the balance after 10 and 3: %d", b)
	}
	// The owner's add-on on the agent's user takes nothing.
	if _, paid, err := s.Addon(panel(ownerID), sold.ID, sl.addon.ID, nil); err != nil || paid != nil {
		t.Errorf("the owner's add-on: %+v %v", paid, err)
	}
	if b := sl.balance(t, agentID); b != 17 {
		t.Errorf("the owner's add-on took units: %d", b)
	}
	// A full cap does not refuse an add-on: it makes no new user.
	if _, err := s.SetCap(root, agentID, intp(0)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Addon(panel(agentID), sold.ID, sl.addon.ID, nil); err != nil {
		t.Errorf("an add-on with the cap full: %v", err)
	}
}

func TestAnAddonWithProfiles(t *testing.T) {
	sl := newSelling(t, 30)
	s := sl.store
	devices, err := s.CreatePlan(root, PlanValues{Name: "Two more devices", Kind: Addon, Duration: 7, Profiles: 2, Cost: intp(4)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPlans(root, agentID, []string{sl.base.ID, devices.ID}); err != nil {
		t.Fatal(err)
	}
	sold, err := sl.sell(agentID, sl.base.ID)
	if err != nil {
		t.Fatal(err)
	}
	names, err := s.AddonCheck(panel(agentID), sold.ID, devices.ID)
	if err != nil || !slices.Equal(names, []string{"P2", "P3"}) {
		t.Fatalf("addon-check: %q %v", names, err)
	}
	// As many certificates as the add-on gives, no other number.
	one := []NewProfile{{ID: cn(t), Name: names[0]}}
	if _, _, err := s.Addon(panel(agentID), sold.ID, devices.ID, one); !errors.Is(err, identity.ErrInvalid) {
		t.Errorf("one certificate for two: %v", err)
	}
	two := append(one, NewProfile{ID: cn(t), Name: names[1]})
	got, paid, err := s.Addon(panel(agentID), sold.ID, devices.ID, two)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Profiles) != 3 || got.Profiles[2].Name != "P3" || got.Duration != 37 || paid == nil || paid.Units != 4 {
		t.Errorf("after the add-on: %+v, paid %+v", got, paid)
	}
	if holder, err := s.Holder(two[1].ID); err != nil || holder.ID != sold.ID {
		t.Errorf("the index of the new profile: %v %v", holder, err)
	}
}

// Every refusal of an add-on writes nothing: no user, no index, no entry.
func TestARefusedAddonChangesNothing(t *testing.T) {
	sl := newSelling(t, 12)
	s := sl.store
	closed, err := s.CreatePlan(root, PlanValues{Name: "Closed", Kind: Addon, Volume: 1, Cost: intp(1)})
	if err != nil {
		t.Fatal(err)
	}
	days, err := s.CreatePlan(root, PlanValues{Name: "Days", Kind: Addon, Duration: 3, Cost: intp(1)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPlans(root, agentID, []string{sl.base.ID, sl.addon.ID, days.ID}); err != nil {
		t.Fatal(err)
	}
	sold, err := sl.sell(agentID, sl.base.ID)
	if err != nil {
		t.Fatal(err)
	}
	theirs := sl.userOf(t, otherAgent)
	free := sl.userOf(t, agentID) // no limit, made by root
	for _, c := range []struct {
		name       string
		req        identity.Request
		user, plan string
		want       error
	}{
		{"another agent's user", panel(agentID), theirs.ID, sl.addon.ID, identity.ErrNotFound},
		{"an add-on not opened", panel(agentID), sold.ID, closed.ID, identity.ErrNotFound},
		{"a plan that is not there", panel(agentID), sold.ID, strings.Repeat("9", 32), identity.ErrNotFound},
		{"a base plan", panel(agentID), sold.ID, sl.base.ID, identity.ErrInvalid},
		{"bytes on a user with no volume limit", panel(agentID), free.ID, sl.addon.ID, identity.ErrInvalid},
		{"days on a user with no time limit", panel(agentID), free.ID, days.ID, identity.ErrInvalid},
		{"a buyer", panel(buyerID), sold.ID, sl.addon.ID, identity.ErrForbidden},
	} {
		credit, _ := os.ReadFile(s.CreditPath())
		user, _ := os.ReadFile(s.userPath(c.user))
		if _, err := s.AddonCheck(c.req, c.user, c.plan); !errors.Is(err, c.want) {
			t.Errorf("%s: addon-check said %v, not %v", c.name, err, c.want)
		}
		if _, _, err := s.Addon(c.req, c.user, c.plan, nil); !errors.Is(err, c.want) {
			t.Errorf("%s: addon said %v, not %v", c.name, err, c.want)
		}
		after, _ := os.ReadFile(s.CreditPath())
		userAfter, _ := os.ReadFile(s.userPath(c.user))
		if string(after) != string(credit) || string(userAfter) != string(user) {
			t.Errorf("%s: something was written", c.name)
		}
	}
	// Short of units: 2 are left, the add-on costs 3.
	if _, err := s.AddonCheck(panel(agentID), sold.ID, sl.addon.ID); !errors.Is(err, ErrInsufficientCredit) {
		t.Errorf("addon-check short of units: %v", err)
	}
	if _, _, err := s.Addon(panel(agentID), sold.ID, sl.addon.ID, nil); !errors.Is(err, ErrInsufficientCredit) {
		t.Errorf("an add-on short of units: %v", err)
	}
	if u, _ := s.Get(root, sold.ID); u.Volume != 50 {
		t.Errorf("the volume after a refused add-on: %d", u.Volume)
	}
}

func TestTheAddonCommands(t *testing.T) {
	sl := newSelling(t, 30)
	f := sl.fixture
	sold, err := sl.sell(agentID, sl.base.ID)
	if err != nil {
		t.Fatal(err)
	}
	caller := "panel:" + agentID
	if rc, out, errText := call(f, "addon-check", "--id", sold.ID, "--plan", sl.addon.ID, "--caller", caller); rc != 0 || out != "" {
		t.Errorf("addon-check: %d %q %q", rc, out, errText)
	}
	rc, out, errText := call(f, "addon", "--id", sold.ID, "--plan", sl.addon.ID, "--caller", caller)
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if rc != 0 || len(lines) != 4 || lines[0] != "user\t"+sold.ID+"\t2" || lines[1] != "limit\tvolume\t55" ||
		lines[2] != "limit\tduration\t30" || !strings.HasPrefix(lines[3], "charge\t") || !strings.HasSuffix(lines[3], "\t3") {
		t.Errorf("addon: %d %q %q", rc, out, errText)
	}
	// Root pays nothing, and says no charge.
	if rc, out, _ := call(f, "addon", "--id", sold.ID, "--plan", sl.addon.ID); rc != 0 || strings.Contains(out, "charge") {
		t.Errorf("root's addon: %d %q", rc, out)
	}
	// Certificates and names go together, with the ledger.
	id := cn(t)
	writeFile(t, filepath.Join(f.ledger, id), "ca_id="+caID+"\nname=x\n")
	for _, args := range [][]string{
		{"addon", "--id", sold.ID, "--plan", sl.addon.ID, "--certs", id},
		{"addon", "--id", sold.ID, "--plan", sl.addon.ID, "--certs", id, "--names", "P2"},
		{"addon", "--id", sold.ID, "--plan", sl.addon.ID, "--certs", id, "--names", "P2,P3", "--ledger", f.ledger},
	} {
		if rc, _, _ := call(f, args...); rc != 2 {
			t.Errorf("%v: %d", args, rc)
		}
	}
	rc, _, errText = call(f, "addon-check", "--id", sold.ID, "--plan", sl.addon.ID, "--caller", "panel:"+otherAgent)
	if rc != 4 || !strings.HasPrefix(errText, "REFUSED: not_found") {
		t.Errorf("another agent: %d %q", rc, errText)
	}
}
