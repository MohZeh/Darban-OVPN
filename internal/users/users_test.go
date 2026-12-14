package users

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/ledger"
)

// The persons of the test's directory, one of each role, and a second agent and buyer.
const (
	ownerID     = "0000000000000000000000000000000a"
	operatorID  = "0000000000000000000000000000000b"
	viewerID    = "0000000000000000000000000000000c"
	agentID     = "0000000000000000000000000000000d"
	buyerID     = "0000000000000000000000000000000e"
	otherAgent  = "0000000000000000000000000000000f"
	otherBuyer  = "00000000000000000000000000000010"
	disabledID  = "00000000000000000000000000000011"
	serverID    = "fedcba9876543210fedcba9876543210"
	caID        = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	persianName = "علی رضایی"
)

var root = identity.Request{Channel: identity.Root}

func panel(id string) identity.Request {
	return identity.Request{Channel: identity.Panel, Actor: identity.Actor{Person: id}}
}

var sales = identity.Request{Channel: identity.Telegram, Actor: identity.Actor{Service: identity.Sales}}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fixture is a server: its identity directory, its CA's database, the records of its clients, and the users' store
// not made yet.
type fixture struct {
	store              *Store
	pki, ledger, files string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	var persons []string
	for _, p := range []struct{ id, role, extra string }{{ownerID, "owner", ""}, {operatorID, "operator", ""},
		{viewerID, "viewer", ""}, {agentID, "agent", ""}, {buyerID, "buyer", ""}, {otherAgent, "agent", ""},
		{otherBuyer, "buyer", ""}, {disabledID, "buyer", `, "disabled": true`}} {
		persons = append(persons, fmt.Sprintf(`{"id": %q, "name": "%s %s", "role": %q, "origin": %q, "version": 1, `+
			`"created": 1700000000%s}`, p.id, p.role, p.id[28:], p.role, serverID, p.extra))
	}
	idFile := filepath.Join(dir, "identity.json")
	writeFile(t, idFile, `{"version": 1, "persons": [`+strings.Join(persons, ", ")+"]}\n")
	f := &fixture{pki: filepath.Join(dir, "pki"), ledger: filepath.Join(dir, "clients"), files: filepath.Join(dir, "out")}
	f.store = &Store{Dir: filepath.Join(dir, "users"), Identity: &identity.Store{Path: idFile}, Shares: f.files,
		Now: func() time.Time { return time.Unix(1800000000, 0) }}
	writeFile(t, filepath.Join(f.pki, "index.txt"), "V\t300101000000Z\t\t1000\tunknown\t/CN=darban-server\n")
	return f
}

// migrated is the fixture with its store made.
func migrated(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	if _, err := f.store.Migrate(root, Sources{PKI: f.pki, Ledger: f.ledger, ServerSerial: "1000"}); err != nil {
		t.Fatal(err)
	}
	return f
}

// cn is the ID of a new client's certificate, as darban-core ledger client new makes it.
func cn(t *testing.T) string {
	t.Helper()
	id, err := ledger.NewID(func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func create(t *testing.T, s *Store, req identity.Request, in NewUser) UserView {
	t.Helper()
	u, err := s.Create(req, in)
	if err != nil {
		t.Fatalf("create %+v: %v", in, err)
	}
	return u
}

func names(u UserView) string {
	var out []string
	for _, p := range u.Profiles {
		out = append(out, p.Name+"="+p.Status)
	}
	return strings.Join(out, " ")
}

func is(t *testing.T, what string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%s: %v, want %v", what, err, want)
	}
}

func TestAUserWithSeveralProfiles(t *testing.T) {
	s := migrated(t).store
	a, b, c := cn(t), cn(t), cn(t)
	u := create(t, s, root, NewUser{Name: "  " + persianName + " ", Profiles: []NewProfile{{ID: a, CAID: caID}, {ID: b}}})
	if u.Name != persianName || u.Engine != Engine || u.Status != Active || u.Version != 1 || u.Volume != 0 ||
		u.Reset != ResetNever || u.Start != StartFirst || u.Started != 0 || names(u) != "P1=active P2=active" {
		t.Fatalf("the new user: %+v", u)
	}
	if u.Profiles[0].ID != a || u.Profiles[0].CAID != caID || u.Profiles[0].Engine != Engine || u.Profiles[1].CAID != "" {
		t.Errorf("its profiles: %+v", u.Profiles)
	}
	if !ValidID(u.ID) {
		t.Errorf("the ID %q is not 128 random bits", u.ID)
	}
	// One more device: a new certificate, the next name free.
	u, err := s.AddProfile(root, u.ID, NewProfile{ID: c})
	if err != nil || names(u) != "P1=active P2=active P3=active" || u.Version != 2 {
		t.Fatalf("a third profile: %+v, %v", u, err)
	}
	if u, err = s.RenameProfile(root, u.ID, b, "گوشی"); err != nil || u.Profiles[1].Name != "گوشی" {
		t.Fatalf("a profile renamed: %+v, %v", u, err)
	}
	if u, err = s.AddProfile(root, u.ID, NewProfile{ID: cn(t)}); err != nil || u.Profiles[3].Name != "P2" {
		t.Errorf("the name a rename freed is given again: %+v, %v", u, err)
	}
	if _, err = s.RenameProfile(root, u.ID, a, "p3"); !errors.Is(err, identity.ErrInvalid) {
		t.Errorf("two profiles of a user with one name: %v", err)
	}
	// Revoked stays listed as revoked; removed is hidden, and found nowhere.
	if u, err = s.RevokeProfile(root, u.ID, a); err != nil || u.Profiles[0].Status != ProfileRevoked ||
		u.Profiles[0].Revoked != 1800000000 {
		t.Fatalf("a profile revoked: %+v, %v", u, err)
	}
	if u, err = s.RemoveProfile(root, "", b); err != nil || names(u) != "P1=revoked P3=active P2=active" {
		t.Fatalf("a profile removed, found by its ID alone: %+v, %v", u, err)
	}
	for _, verb := range []func() error{
		func() error { _, err := s.RenameProfile(root, u.ID, b, "x"); return err },
		func() error { _, err := s.RevokeProfile(root, "", b); return err },
		func() error { _, err := s.RemoveProfile(root, u.ID, b); return err },
	} {
		is(t, "a removed profile", verb(), identity.ErrNotFound)
	}
	got, err := s.Get(root, u.ID)
	if err != nil || names(got) != "P1=revoked P3=active P2=active" {
		t.Errorf("get: %+v, %v", got, err)
	}
	// The file keeps the removed profile, so no other user can ever take its certificate.
	_, err = s.Create(root, NewUser{Name: "thief", Profiles: []NewProfile{{ID: b}}})
	is(t, "a removed profile given to another user", err, ErrInUse)
	_, err = s.AddProfile(root, u.ID, NewProfile{ID: c})
	is(t, "a profile the user has already", err, ErrInUse)
	if u, err = s.Rename(root, u.ID, "Ali"); err != nil || u.Name != "Ali" {
		t.Errorf("a user renamed: %+v, %v", u, err)
	}
}

func TestNoStoreBeforeTheMigration(t *testing.T) {
	f := newFixture(t)
	_, err := f.store.Create(root, NewUser{Name: "early", Profiles: []NewProfile{{ID: cn(t)}}})
	is(t, "a user before the store was made", err, ErrNoStore)
	_, err = f.store.CreatePlan(root, PlanValues{Name: "p", Kind: Addon})
	is(t, "a plan before the store was made", err, ErrNoStore)
	if _, err := os.Lstat(f.store.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the store was made: %v", err)
	}
	if page, err := f.store.List(root, Query{Page: 1}); err != nil || page.Total != 0 {
		t.Errorf("no store lists no user: %+v, %v", page, err)
	}
}

// G4 and G20: a name with a line break, a carriage return or any other control character is refused, and nothing is
// written: no user, so no profile and no file of one.
func TestNamesWithControlCharactersAreRefused(t *testing.T) {
	s := migrated(t).store
	u := create(t, s, root, NewUser{Name: "ok", Profiles: []NewProfile{{ID: cn(t)}}})
	plan, err := s.CreatePlan(root, PlanValues{Name: "plan", Kind: Addon})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadDir(s.Dir)
	for _, bad := range []string{"x\nup /bin/sh", "x\r\nscript-security 2", "x\n", "\tx", "x\x00", "x\u0085y", "",
		strings.Repeat("ن", 65)} {
		_, err := s.Create(root, NewUser{Name: bad, Profiles: []NewProfile{{ID: cn(t)}}})
		is(t, fmt.Sprintf("users.create %q", bad), err, identity.ErrInvalid)
		// A new profile without a name is given the next of P1, P2...
		if bad != "" {
			_, err = s.Create(root, NewUser{Name: "y", Profiles: []NewProfile{{ID: cn(t), Name: bad}}})
			is(t, fmt.Sprintf("a new profile %q", bad), err, identity.ErrInvalid)
		}
		_, err = s.Rename(root, u.ID, bad)
		is(t, fmt.Sprintf("users.rename %q", bad), err, identity.ErrInvalid)
		_, err = s.RenameProfile(root, u.ID, u.Profiles[0].ID, bad)
		is(t, fmt.Sprintf("profiles.rename %q", bad), err, identity.ErrInvalid)
		_, err = s.CreatePlan(root, PlanValues{Name: bad, Kind: Addon})
		is(t, fmt.Sprintf("plans.create %q", bad), err, identity.ErrInvalid)
		_, err = s.UpdatePlan(root, plan.ID, PlanValues{Name: bad, Kind: Addon})
		is(t, fmt.Sprintf("plans.update %q", bad), err, identity.ErrInvalid)
	}
	after, _ := os.ReadDir(s.Dir)
	if len(after) != len(before) {
		t.Errorf("a refused name wrote a file: %d files, then %d", len(before), len(after))
	}
	got, _ := s.Get(root, u.ID)
	if got.Name != "ok" || got.Profiles[0].Name != "P1" || got.Version != 1 {
		t.Errorf("the user changed: %+v", got)
	}
	// A profile's ID is the common name of a certificate: never free text.
	for _, bad := range []string{"x\nup", "علی", "../x", "server", ""} {
		_, err := s.AddProfile(root, u.ID, NewProfile{ID: bad})
		is(t, fmt.Sprintf("a profile ID %q", bad), err, identity.ErrInvalid)
	}
	// The name a file of the profile is offered under is ASCII-safe, whatever the user's name (G5, option B).
	if got := ledger.Offered("k3m9x2p7q4w8r5t6", persianName, nil); got != "darban-k3m9x2" {
		t.Errorf("the file of a Persian name is offered as %q", got)
	}
}

// H5: ownership limits every list and lookup. An object the caller does not own is not_found, as one that is not
// there, whatever its ID.
func TestOwnership(t *testing.T) {
	s := migrated(t).store
	mine := create(t, s, root, NewUser{Name: "mine", Owner: buyerID, Profiles: []NewProfile{{ID: cn(t)}}})
	agents := create(t, s, panel(operatorID), NewUser{Name: "agent's", Owner: agentID, Profiles: []NewProfile{{ID: cn(t)}}})
	theirs := create(t, s, root, NewUser{Name: "theirs", Owner: otherBuyer, Profiles: []NewProfile{{ID: cn(t)}}})
	staffs := create(t, s, panel(ownerID), NewUser{Name: "staff's", Profiles: []NewProfile{{ID: cn(t)}}})

	page, err := s.List(panel(buyerID), Query{Page: 1})
	if err != nil || page.Total != 1 || page.Users[0].ID != mine.ID {
		t.Fatalf("a buyer's list: %+v, %v", page, err)
	}
	if page, _ := s.List(panel(buyerID), Query{Page: 1, Search: "theirs"}); page.Total != 0 {
		t.Errorf("a buyer finds another's user by name: %+v", page)
	}
	if page, _ := s.List(panel(buyerID), Query{Page: 1, Search: theirs.Profiles[0].ID}); page.Total != 0 {
		t.Errorf("a buyer finds another's user by a profile: %+v", page)
	}
	if page, _ := s.List(panel(agentID), Query{Page: 1}); page.Total != 1 || page.Users[0].ID != agents.ID {
		t.Errorf("an agent's list: %+v", page)
	}
	for _, who := range []string{ownerID, operatorID, viewerID} {
		if page, _ := s.List(panel(who), Query{Page: 1}); page.Total != 4 {
			t.Errorf("%s lists %d users", who, page.Total)
		}
	}
	for _, id := range []string{theirs.ID, agents.ID, staffs.ID, "ffffffffffffffffffffffffffffffff", "not an ID"} {
		_, err := s.Get(panel(buyerID), id)
		is(t, "a buyer gets another's user", err, identity.ErrNotFound)
	}
	if _, err := s.Get(panel(buyerID), mine.ID); err != nil {
		t.Errorf("a buyer gets their own: %v", err)
	}
	// Agents and buyers act on their own profiles only: rename and revoke.
	other := theirs.Profiles[0].ID
	_, err = s.RenameProfile(panel(buyerID), "", other, "x")
	is(t, "a buyer renames another's profile", err, identity.ErrNotFound)
	_, err = s.RevokeProfile(panel(buyerID), theirs.ID, other)
	is(t, "a buyer revokes another's profile", err, identity.ErrNotFound)
	if _, err := s.RenameProfile(panel(buyerID), "", mine.Profiles[0].ID, "Laptop"); err != nil {
		t.Errorf("a buyer renames their own profile: %v", err)
	}
	if _, err := s.RevokeProfile(panel(agentID), agents.ID, agents.Profiles[0].ID); err != nil {
		t.Errorf("an agent revokes their own user's profile: %v", err)
	}
	is(t, "Allowed for another's user", s.Allowed(panel(buyerID), "profiles.revoke", theirs.ID), identity.ErrNotFound)
	if err := s.Allowed(panel(buyerID), "profiles.revoke", mine.ID); err != nil {
		t.Errorf("Allowed for their own: %v", err)
	}
	// An agent makes a user only by selling one from a plan opened for them (G23, credit_test.go and sale_test.go), and
	// neither adds to nor removes from a user; a buyer and a viewer do none of it.
	_, err = s.Create(panel(agentID), NewUser{Name: "x", Owner: agentID, Profiles: []NewProfile{{ID: cn(t)}}})
	is(t, "an agent makes a user without a plan", err, identity.ErrInvalid)
	for _, who := range []string{agentID, buyerID, viewerID} {
		if who != agentID {
			_, err := s.Create(panel(who), NewUser{Name: "x", Owner: who, Profiles: []NewProfile{{ID: cn(t)}}})
			is(t, who+" makes a user", err, identity.ErrForbidden)
		}
		_, err = s.AddProfile(panel(who), mine.ID, NewProfile{ID: cn(t)})
		is(t, who+" adds a profile", err, identity.ErrForbidden)
		_, err = s.RemoveProfile(panel(who), mine.ID, mine.Profiles[0].ID)
		is(t, who+" removes a profile", err, identity.ErrForbidden)
		_, err = s.Rename(panel(who), mine.ID, "x")
		is(t, who+" renames a user", err, identity.ErrForbidden)
	}
	// A disabled person, or one not in the directory, may do nothing.
	for _, who := range []string{disabledID, "99999999999999999999999999999999"} {
		_, err := s.List(panel(who), Query{Page: 1})
		is(t, "a person who cannot act", err, identity.ErrForbidden)
	}
}

func TestOwnersOfNewUsers(t *testing.T) {
	s := migrated(t).store
	u := create(t, s, sales, NewUser{Name: "bought", Owner: buyerID, Profiles: []NewProfile{{ID: cn(t)}}})
	if u.Owner != buyerID {
		t.Errorf("sales made %+v", u)
	}
	for _, c := range []struct {
		req   identity.Request
		owner string
	}{{sales, ""}, {sales, agentID}, {sales, ownerID}, {root, operatorID}, {root, viewerID}, {root, disabledID},
		{root, "99999999999999999999999999999999"}, {root, "Ali"}} {
		_, err := s.Create(c.req, NewUser{Name: "x", Owner: c.owner, Profiles: []NewProfile{{ID: cn(t)}}})
		is(t, fmt.Sprintf("%+v makes a user for %q", c.req.Actor, c.owner), err, identity.ErrInvalid)
	}
	_, err := s.Create(identity.Request{Channel: identity.Panel, Actor: identity.Actor{Service: identity.Sales}},
		NewUser{Name: "x", Owner: buyerID})
	is(t, "sales in the panel", err, identity.ErrForbidden)
}

// The volume, duration, start and reset of a user: for the owner and operators only, always.
func TestSetters(t *testing.T) {
	s := migrated(t).store
	u := create(t, s, root, NewUser{Name: "limits", Owner: agentID, Profiles: []NewProfile{{ID: cn(t)}}})
	for _, who := range []identity.Request{panel(agentID), panel(buyerID), panel(viewerID), sales} {
		_, err := s.SetVolume(who, u.ID, 1)
		is(t, "set_volume", err, identity.ErrForbidden)
		_, err = s.SetDuration(who, u.ID, 1)
		is(t, "set_duration", err, identity.ErrForbidden)
		_, err = s.SetStart(who, u.ID, StartCreated, 0)
		is(t, "set_start", err, identity.ErrForbidden)
		_, err = s.SetReset(who, u.ID, Reset30)
		is(t, "set_reset", err, identity.ErrForbidden)
	}
	got, err := s.SetVolume(panel(operatorID), u.ID, 100<<30)
	if err != nil || got.Volume != 100<<30 {
		t.Fatalf("set_volume: %+v, %v", got, err)
	}
	if got, err = s.SetDuration(panel(ownerID), u.ID, 30); err != nil || got.Duration != 30 {
		t.Errorf("set_duration: %+v, %v", got, err)
	}
	if got, err = s.SetReset(root, u.ID, Reset30); err != nil || got.Reset != Reset30 {
		t.Errorf("set_reset: %+v, %v", got, err)
	}
	if got, err = s.SetStart(root, u.ID, StartCreated, 0); err != nil || got.Start != StartAt || got.Started != got.Created {
		t.Errorf("start from the creation: %+v, %v", got, err)
	}
	if got, err = s.SetStart(root, u.ID, StartAt, 1700000000); err != nil || got.Started != 1700000000 {
		t.Errorf("start at a time: %+v, %v", got, err)
	}
	if got, err = s.SetStart(root, u.ID, StartFirst, 0); err != nil || got.Start != StartFirst || got.Started != 0 {
		t.Errorf("start at the first connection again: %+v, %v", got, err)
	}
	if got.Version != 7 {
		t.Errorf("six changes give version %d", got.Version)
	}
	for what, err := range map[string]error{
		"a volume too large": func() error { _, err := s.SetVolume(root, u.ID, MaxVolume+1); return err }(),
		"negative days":      func() error { _, err := s.SetDuration(root, u.ID, -1); return err }(),
		"too many days":      func() error { _, err := s.SetDuration(root, u.ID, MaxDays+1); return err }(),
		"a reset by month":   func() error { _, err := s.SetReset(root, u.ID, "monthly"); return err }(),
		"a start of no kind": func() error { _, err := s.SetStart(root, u.ID, "later", 0); return err }(),
		"a start at no time": func() error { _, err := s.SetStart(root, u.ID, StartAt, 0); return err }(),
		"first with a time":  func() error { _, err := s.SetStart(root, u.ID, StartFirst, 5); return err }(),
	} {
		is(t, what, err, identity.ErrInvalid)
	}
	_, err = s.SetVolume(root, "ffffffffffffffffffffffffffffffff", 1)
	is(t, "a user that is not there", err, identity.ErrNotFound)
}

func TestPlans(t *testing.T) {
	s := migrated(t).store
	base, err := s.CreatePlan(root, PlanValues{Name: "سه ماهه", Kind: Base, Volume: 100 << 30, Duration: 90,
		Reset: Reset30, Start: StartCreated, Profiles: 2})
	if err != nil || !ValidID(base.ID) || base.Version != 1 {
		t.Fatalf("a base plan: %+v, %v", base, err)
	}
	addon, err := s.CreatePlan(panel(operatorID), PlanValues{Name: "+10GB", Kind: Addon, Volume: 10 << 30})
	if err != nil {
		t.Fatal(err)
	}
	for what, in := range map[string]PlanValues{
		"a kind of no plan":       {Name: "x", Kind: "monthly", Reset: ResetNever, Start: StartFirst, Profiles: 1},
		"a base without profiles": {Name: "x", Kind: Base, Reset: ResetNever, Start: StartFirst},
		"a base without a reset":  {Name: "x", Kind: Base, Start: StartFirst, Profiles: 1},
		"an add-on with a start":  {Name: "x", Kind: Addon, Start: StartFirst},
		"a start at a time":       {Name: "x", Kind: Base, Reset: ResetNever, Start: StartAt, Profiles: 1},
	} {
		_, err := s.CreatePlan(root, in)
		is(t, what, err, identity.ErrInvalid)
	}
	// A user made from a base plan starts with its values; the owner and operators change them afterwards.
	u := create(t, s, root, NewUser{Name: "planned", Plan: base.ID, Profiles: []NewProfile{{ID: cn(t)}}})
	if u.Plan != base.ID || u.Volume != 100<<30 || u.Duration != 90 || u.Reset != Reset30 || u.Start != StartAt ||
		u.Started != u.Created {
		t.Errorf("a user of the plan: %+v", u)
	}
	if got, err := s.SetVolume(root, u.ID, 1); err != nil || got.Volume != 1 {
		t.Errorf("its volume changed: %+v, %v", got, err)
	}
	_, err = s.Create(root, NewUser{Name: "x", Plan: addon.ID})
	is(t, "a user of an add-on", err, identity.ErrInvalid)
	_, err = s.Create(root, NewUser{Name: "x", Plan: "ffffffffffffffffffffffffffffffff"})
	is(t, "a user of no plan", err, identity.ErrNotFound)

	if plans, err := s.Plans(panel(viewerID)); err != nil || len(plans) != 2 || plans[0].ID != addon.ID {
		t.Errorf("plans.list: %+v, %v", plans, err)
	}
	// An agent's plans are those the owner opened for them (agents.set_plans): none here.
	if plans, err := s.Plans(panel(agentID)); err != nil || len(plans) != 0 {
		t.Errorf("an agent's plans: %+v, %v", plans, err)
	}
	_, err = s.GetPlan(panel(agentID), base.ID)
	is(t, "an agent gets a plan", err, identity.ErrNotFound)
	_, err = s.Plans(panel(buyerID))
	is(t, "a buyer lists the plans", err, identity.ErrForbidden)
	for _, who := range []string{viewerID, agentID, buyerID} {
		_, err := s.CreatePlan(panel(who), PlanValues{Name: "x", Kind: Addon})
		is(t, who+" makes a plan", err, identity.ErrForbidden)
	}
	updated, err := s.UpdatePlan(root, base.ID, PlanValues{Name: "سه ماهه", Kind: Base, Volume: 1 << 30, Duration: 90,
		Reset: ResetNever, Start: StartFirst, Profiles: 3})
	if err != nil || updated.Version != 2 || updated.Created != base.Created || updated.Profiles != 3 {
		t.Errorf("plans.update: %+v, %v", updated, err)
	}
	_, err = s.UpdatePlan(root, base.ID, PlanValues{Name: "x", Kind: Addon})
	is(t, "a plan that changes kind", err, identity.ErrInvalid)
	if got, _ := s.Get(root, u.ID); got.Volume != 1 || got.Duration != 90 {
		t.Errorf("a user keeps their values when the plan changes: %+v", got)
	}
	if err := s.RemovePlan(root, base.ID); err != nil {
		t.Fatal(err)
	}
	is(t, "a removed plan", s.RemovePlan(root, base.ID), identity.ErrNotFound)
	if got, _ := s.Get(root, u.ID); got.Plan != base.ID {
		t.Errorf("a user keeps the ID of a removed plan: %+v", got)
	}
}

func TestListSearchAndPages(t *testing.T) {
	f := migrated(t)
	s := f.store
	var made []UserView
	for i := range 7 {
		made = append(made, create(t, s, root, NewUser{Name: fmt.Sprintf("user %d", i), Profiles: []NewProfile{{ID: cn(t)}}}))
	}
	persian := create(t, s, root, NewUser{Name: persianName, Profiles: []NewProfile{{ID: cn(t)}, {ID: cn(t)}}})
	if _, err := s.SetVolume(root, made[0].ID, 5); err != nil {
		t.Fatal(err)
	}
	page, err := s.List(root, Query{Page: 2, PerPage: 3})
	if err != nil || page.Total != 8 || page.Pages != 3 || len(page.Users) != 3 || page.Users[0].Name != "user 3" {
		t.Fatalf("page 2: %+v, %v", page, err)
	}
	if page, _ := s.List(root, Query{Page: 4, PerPage: 3}); len(page.Users) != 0 || page.Total != 8 {
		t.Errorf("a page after the last: %+v", page)
	}
	for search, want := range map[string]string{
		"USER 5":                          made[5].ID,
		"رضایی":                           persian.ID,
		made[2].ID:                        made[2].ID,
		persian.Profiles[1].ID:            persian.ID,
		strings.ToUpper(made[4].ID[:12]):  "",
		made[6].Profiles[0].ID[:8] + "zz": "",
	} {
		page, err := s.List(root, Query{Page: 1, Search: search})
		if err != nil || (want == "") != (page.Total == 0) || want != "" && (page.Total != 1 || page.Users[0].ID != want) {
			t.Errorf("search %q: %+v, %v", search, page, err)
		}
	}
	// By the ID of a share of a file kept on the server: its record names the profile it was made for.
	profile := made[3].Profiles[0].ID
	ovpn := filepath.Join(f.files, profile+".ovpn")
	writeFile(t, ovpn, "client\n")
	if err := ledger.WriteShare(ovpn, ledger.Share{ID: "0123456789abcdef", Name: profile, Created: "1", Expires: "2"}); err != nil {
		t.Fatal(err)
	}
	if page, _ := s.List(root, Query{Page: 1, Search: "0123456789ABCDEF"}); page.Total != 1 || page.Users[0].ID != made[3].ID {
		t.Errorf("search by a share: %+v", page)
	}
	if page, _ := s.List(root, Query{Page: 1, Status: Suspended}); page.Total != 0 {
		t.Errorf("no user is suspended: %+v", page)
	}
	for _, q := range []Query{{Page: 0}, {Page: 1, PerPage: MaxPerPage + 1}, {Page: 1, Status: "gone"},
		{Page: 1, Search: "x\ny"}} {
		_, err := s.List(root, q)
		is(t, fmt.Sprintf("%+v", q), err, identity.ErrInvalid)
	}
}

// H6: a user whose file cannot be read is left as it was. It is never written, and the others still work.
func TestADamagedUserIsLeftAsItIs(t *testing.T) {
	s := migrated(t).store
	good := create(t, s, root, NewUser{Name: "good", Profiles: []NewProfile{{ID: cn(t)}}})
	bad := create(t, s, root, NewUser{Name: "bad", Profiles: []NewProfile{{ID: cn(t)}}})
	path := s.userPath(bad.ID)
	damaged := `{"format": 1, "id": "` + bad.ID + `", "Name": "bad"}` + "\n"
	writeFile(t, path, damaged)
	for what, err := range map[string]error{
		"get":    func() error { _, err := s.Get(root, bad.ID); return err }(),
		"rename": func() error { _, err := s.Rename(root, bad.ID, "x"); return err }(),
		"volume": func() error { _, err := s.SetVolume(root, bad.ID, 1); return err }(),
		"add":    func() error { _, err := s.AddProfile(root, bad.ID, NewProfile{ID: cn(t)}); return err }(),
	} {
		is(t, what, err, ledger.ErrDamaged)
	}
	if data, _ := os.ReadFile(path); string(data) != damaged {
		t.Errorf("the damaged file was written: %q", data)
	}
	page, err := s.List(root, Query{Page: 1})
	if err != nil || page.Total != 1 || len(page.Damaged) != 1 || page.Damaged[0] != bad.ID {
		t.Errorf("the list: %+v, %v", page, err)
	}
	if page, _ := s.List(panel(buyerID), Query{Page: 1}); len(page.Damaged) != 0 {
		t.Errorf("a buyer is told of a damaged user: %+v", page)
	}
	if _, err := s.Rename(root, good.ID, "still good"); err != nil {
		t.Errorf("another user: %v", err)
	}
	// The plans too.
	writeFile(t, s.plansPath(), "{\n")
	_, err = s.CreatePlan(root, PlanValues{Name: "x", Kind: Addon})
	is(t, "plans that cannot be read", err, ledger.ErrDamaged)
	if data, _ := os.ReadFile(s.plansPath()); string(data) != "{\n" {
		t.Errorf("the plans were written: %q", data)
	}
}

// The index of the profiles is made again when it is not there, and a line no user's file confirms is no claim.
func TestTheIndexOfTheProfiles(t *testing.T) {
	s := migrated(t).store
	a := cn(t)
	u := create(t, s, root, NewUser{Name: "a", Profiles: []NewProfile{{ID: a}}})
	data, err := os.ReadFile(s.indexPath())
	if err != nil || string(data) != a+"\t"+u.ID+"\n" {
		t.Fatalf("the index: %q, %v", data, err)
	}
	if err := os.Remove(s.indexPath()); err != nil {
		t.Fatal(err)
	}
	_, err = s.Create(root, NewUser{Name: "b", Profiles: []NewProfile{{ID: a}}})
	is(t, "a profile held, without an index", err, ErrInUse)
	if _, err := s.RevokeProfile(root, "", a); err != nil {
		t.Errorf("a profile found by its ID, without an index: %v", err)
	}
	// A claim a stopped write left: the user it names does not hold the profile.
	stale := cn(t)
	writeFile(t, s.indexPath(), stale+"\t"+u.ID+"\n")
	if _, err := s.Create(root, NewUser{Name: "c", Profiles: []NewProfile{{ID: stale}}}); err != nil {
		t.Errorf("a profile only a stale line names: %v", err)
	}
	writeFile(t, s.indexPath(), "not an index\n")
	_, err = s.Create(root, NewUser{Name: "d", Profiles: []NewProfile{{ID: cn(t)}}})
	is(t, "an index that cannot be read", err, ledger.ErrDamaged)
	if data, _ := os.ReadFile(s.indexPath()); string(data) != "not an index\n" {
		t.Errorf("the damaged index was written: %q", data)
	}
}
