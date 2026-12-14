//go:build linux

package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/users"
)

// made is the record of darban user create for the user id.
func made(id string) string {
	return fmt.Sprintf(`{"kind":"user","fields":{"id":%q,"event":"created"}}`, id)
}

// users.create runs darban user create for the caller, so the store checks again what this caller may make; an agent
// sells only from a plan opened for them, with at most the profiles it gives, and the credit's refusals keep their codes.
func TestUsersCreateThroughTheInterface(t *testing.T) {
	srv := newServer(t)
	if err := srv.WriteAccess(identity.Telegram, ChannelAccess{Open: true, Scopes: DefaultAccess().Telegram.Scopes}); err != nil {
		t.Fatal(err)
	}
	root := identity.Request{Channel: identity.Root}
	cost := 10
	plan, err := srv.Host.Users.CreatePlan(root, users.PlanValues{Name: "Two devices", Kind: users.Base, Duration: 30,
		Reset: users.ResetNever, Start: users.StartFirst, Profiles: 2, Cost: &cost})
	if err != nil {
		t.Fatal(err)
	}
	closed, err := srv.Host.Users.CreatePlan(root, users.PlanValues{Name: "Closed", Kind: users.Base,
		Reset: users.ResetNever, Start: users.StartFirst, Profiles: 1, Cost: &cost})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Host.Users.SetPlans(root, srv.mine.id, []string{plan.ID}); err != nil {
		t.Fatal(err)
	}
	last := func() []string { return srv.asked[len(srv.asked)-1] }

	// An agent's sale: run for them, with the plan and the name of the first profile; the second is darban profile add.
	srv.answer = doc("user create", "ok", 0, "null", made(srv.sara))
	var got v1.User
	result(t, srv.panel(srv.mine, "users.create", fmt.Sprintf(`{"name":"Sara","plan":%q,"profiles":[{"name":"Phone"},{"name":"Laptop"}]}`,
		plan.ID)), &got)
	if got.ID != srv.sara {
		t.Errorf("the user sold: %+v", got)
	}
	n := len(srv.asked)
	if n < 2 || !slices.Equal(srv.asked[n-2], []string{"user", "create", "--json", "--caller", "panel:" + srv.mine.id,
		"--plan", plan.ID, "--profile-name", "Phone", "--", "Sara"}) ||
		!slices.Equal(srv.asked[n-1], []string{"profile", "add", "--json", "--", srv.sara, "Laptop"}) {
		t.Errorf("what darban was asked: %q", srv.asked[max(n-2, 0):])
	}

	// Refused before darban runs: a plan not opened, no plan, more profiles than the plan's, a value of the agent's.
	for _, c := range []struct{ name, params, code string }{
		{"a plan not opened", fmt.Sprintf(`{"name":"A","plan":%q}`, closed.ID), "not_found"},
		{"a plan not there", `{"name":"A","plan":"99999999999999999999999999999999"}`, "not_found"},
		{"no plan", `{"name":"A"}`, "invalid"},
		{"three profiles", fmt.Sprintf(`{"name":"A","plan":%q,"profiles":[{},{},{}]}`, plan.ID), "invalid"},
	} {
		before := len(srv.asked)
		if resp := srv.panel(srv.mine, "users.create", c.params); resp.Error != c.code || len(srv.asked) != before {
			t.Errorf("%s: %+v, darban asked %d times", c.name, resp, len(srv.asked)-before)
		}
	}
	// The other agent has no plan opened: the same plan is not_found to them.
	if resp := srv.panel(srv.theirs, "users.create", fmt.Sprintf(`{"name":"A","plan":%q}`, plan.ID)); resp.Error != "not_found" {
		t.Errorf("a plan opened for another agent: %+v", resp)
	}

	// What the store refuses under the lock keeps its code, and failed means nothing was issued.
	for reason, want := range map[string]string{"insufficient_credit": "DRB-CRED-301", "agent_cap_reached": "DRB-CRED-302",
		"not_found": "", "invalid": ""} {
		srv.answer = doc("user create", "failed", 1, reason, "")
		resp := srv.panel(srv.mine, "users.create", fmt.Sprintf(`{"name":"B","plan":%q}`, plan.ID))
		if resp.Status != v1.StatusFailed || resp.Error != reason || want != "" && resp.Code != want {
			t.Errorf("%s: %+v", reason, resp)
		}
	}

	// A certificate signed whose issue failed: partial, with no user, never failed.
	srv.answer = doc("user create", "partial", 3, "error",
		`{"kind":"partial","fields":{"what":"profile","id":"k7m2p9xq4tw8n3rb","detail":"the certificate is signed, and its user was not made"}}`)
	resp := srv.panel(srv.mine, "users.create", fmt.Sprintf(`{"name":"C","plan":%q}`, plan.ID))
	if resp.Status != v1.StatusPartial || len(resp.Partial) != 1 || resp.Partial[0].What != "profile" ||
		!strings.Contains(string(resp.Result), `"name":"C"`) {
		t.Errorf("a signed certificate whose user was not made: %+v", resp)
	}

	// The owner and an operator make anyone's user, with values of their own; the owner's is run as the owner.
	srv.answer = doc("user create", "ok", 0, "null", made(srv.omid))
	result(t, srv.panel(srv.owner, "users.create", fmt.Sprintf(`{"name":"Omid","owner":%q,"volume":5,"duration":7,"reset":"30d","start":"created"}`,
		srv.theirs.id)), &got)
	if !slices.Equal(last(), []string{"user", "create", "--json", "--caller", "panel:" + srv.owner.id, "--owner", srv.theirs.id,
		"--volume", "5", "--days", "7", "--reset", "30d", "--start", "created", "--", "Omid"}) {
		t.Errorf("the owner's: %q", last())
	}
	for _, bad := range []string{`{"name":"D","reset":"weekly"}`, `{"name":"D","start":"at"}`, `{"name":"D","duration":-1}`,
		`{"name":"D","owner":"x"}`, `{"name":"D","plan":"x"}`} {
		before := len(srv.asked)
		if resp := srv.panel(srv.owner, "users.create", bad); resp.Error != "invalid" || len(srv.asked) != before {
			t.Errorf("%s: %+v", bad, resp)
		}
	}
	// Sales, for a buyer.
	buyer := srv.add(identity.Buyer, 0)
	srv.answer = doc("user create", "ok", 0, "null", made(srv.omid))
	if resp := srv.sales("users.create", fmt.Sprintf(`{"name":"Bo","owner":%q}`, buyer.id), "order-sale-1"); resp.Status == v1.StatusFailed {
		t.Errorf("sales: %+v", resp)
	}
	if !slices.Equal(last()[:5], []string{"user", "create", "--json", "--caller", "sales"}) {
		t.Errorf("sales' caller: %q", last())
	}
	// A viewer and a buyer make no user, and darban is not asked.
	before := len(srv.asked)
	if resp := srv.panel(buyer, "users.create", `{"name":"E"}`); resp.Status != v1.StatusFailed || len(srv.asked) != before {
		t.Errorf("a buyer: %+v", resp)
	}
}

// users.addon runs darban user addon for the caller; an agent's add-on is one opened for them, on their own user, and
// the result has its cost and the agent's balance after it.
func TestUsersAddonThroughTheInterface(t *testing.T) {
	srv := newServer(t)
	root := identity.Request{Channel: identity.Root}
	cost := 3
	addon, err := srv.Host.Users.CreatePlan(root, users.PlanValues{Name: "More", Kind: users.Addon, Volume: 5, Cost: &cost})
	if err != nil {
		t.Fatal(err)
	}
	closed, err := srv.Host.Users.CreatePlan(root, users.PlanValues{Name: "Closed", Kind: users.Addon, Volume: 5, Cost: &cost})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Host.Users.SetPlans(root, srv.mine.id, []string{addon.ID}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.Host.Users.CreditAdd(root, srv.mine.id, 20, ""); err != nil {
		t.Fatal(err)
	}
	last := func() []string { return srv.asked[len(srv.asked)-1] }

	srv.answer = doc("user addon", "ok", 0, "null", `{"kind":"charge","fields":{"entry":"0123456789abcdef0123456789abcdef","units":"3"}}`)
	var got v1.Addon
	result(t, srv.panel(srv.mine, "users.addon", fmt.Sprintf(`{"user":%q,"plan":%q}`, srv.sara, addon.ID)), &got)
	if !slices.Equal(last(), []string{"user", "addon", "--json", "--caller", "panel:" + srv.mine.id, "--", srv.sara, addon.ID}) {
		t.Errorf("what darban was asked: %q", last())
	}
	if got.User.ID != srv.sara || got.Cost != 3 || got.Balance == nil || *got.Balance != 20 {
		t.Errorf("the agent's add-on: %+v", got)
	}

	// Refused before darban runs: another agent's user, an add-on not opened, a version that is not the user's.
	for _, c := range []struct{ name, params, code string }{
		{"another agent's user", fmt.Sprintf(`{"user":%q,"plan":%q}`, srv.omid, addon.ID), "not_found"},
		{"an add-on not opened", fmt.Sprintf(`{"user":%q,"plan":%q}`, srv.sara, closed.ID), "not_found"},
		{"not a plan", fmt.Sprintf(`{"user":%q,"plan":"x"}`, srv.sara), "invalid"},
		{"another version", fmt.Sprintf(`{"user":%q,"plan":%q,"if_version":99}`, srv.sara, addon.ID), "conflict"},
	} {
		before := len(srv.asked)
		if resp := srv.panel(srv.mine, "users.addon", c.params); resp.Error != c.code || len(srv.asked) != before {
			t.Errorf("%s: %+v, darban asked %d times", c.name, resp, len(srv.asked)-before)
		}
	}
	// What the store refuses under the lock keeps its code.
	srv.answer = doc("user addon", "failed", 1, "insufficient_credit", "")
	if resp := srv.panel(srv.mine, "users.addon", fmt.Sprintf(`{"user":%q,"plan":%q}`, srv.sara, addon.ID)); resp.Code != "DRB-CRED-301" {
		t.Errorf("short of units: %+v", resp)
	}
	// Certificates issued for an add-on that was not put on the user: partial, with the user as they are.
	srv.answer = doc("user addon", "partial", 3, "error", fmt.Sprintf(
		`{"kind":"partial","fields":{"what":"addon","id":%q,"detail":"1 certificate(s) issued for the add-on, and it was not put on the user"}}`, srv.sara))
	resp := srv.panel(srv.mine, "users.addon", fmt.Sprintf(`{"user":%q,"plan":%q}`, srv.sara, addon.ID))
	if resp.Status != v1.StatusPartial || len(resp.Partial) != 1 || resp.Partial[0].What != "addon" {
		t.Errorf("certificates without the add-on: %+v", resp)
	}
	// The owner's add-on, on anyone's user, is run as the owner: no cost, no balance.
	srv.answer = doc("user addon", "ok", 0, "null", "")
	result(t, srv.panel(srv.owner, "users.addon", fmt.Sprintf(`{"user":%q,"plan":%q}`, srv.omid, closed.ID)), &got)
	if got.Cost != 0 || got.Balance != nil || last()[4] != "panel:"+srv.owner.id {
		t.Errorf("the owner's add-on: %+v, %q", got, last())
	}
}
