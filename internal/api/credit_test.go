//go:build linux

package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/users"
)

// sales is a request of the bot's sales, with a request_id: the order ID of a payment.
func (srv *server) sales(verb, params, order string) v1.Response {
	srv.t.Helper()
	return srv.send(Bot, v1.Request{Verb: verb, RequestID: order, Actor: &v1.Actor{Service: "sales"},
		Params: json.RawMessage(params)})
}

func TestTheCreditThroughTheInterface(t *testing.T) {
	srv := newServer(t)
	if err := srv.WriteAccess(identity.Telegram, ChannelAccess{Open: true, Scopes: DefaultAccess().Telegram.Scopes}); err != nil {
		t.Fatal(err)
	}
	root := identity.Request{Channel: identity.Root}
	cost := 10
	plan, err := srv.Host.Users.CreatePlan(root, users.PlanValues{Name: "Monthly", Kind: users.Base, Duration: 30,
		Reset: users.ResetNever, Start: users.StartFirst, Profiles: 1, Cost: &cost})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Host.Users.CreatePlan(root, users.PlanValues{Name: "Hidden", Kind: users.Addon, Volume: 1}); err != nil {
		t.Fatal(err)
	}
	mine := fmt.Sprintf(`{"agent":%q}`, srv.mine.id)

	var credit v1.Credit
	result(t, srv.panel(srv.owner, "agents.set_plans", fmt.Sprintf(`{"agent":%q,"plans":[%q]}`, srv.mine.id, plan.ID)), &credit)
	if len(credit.Plans) != 1 || credit.Plans[0] != plan.ID || credit.ActiveUsers != 1 {
		t.Errorf("set_plans: %+v", credit)
	}
	result(t, srv.panel(srv.owner, "agents.set_cap", fmt.Sprintf(`{"agent":%q,"cap":3}`, srv.mine.id)), &credit)
	if credit.Cap == nil || *credit.Cap != 3 {
		t.Errorf("set_cap: %+v", credit)
	}
	var added v1.CreditAdded
	result(t, srv.panel(srv.owner, "agents.credit_add", fmt.Sprintf(`{"agent":%q,"units":100}`, srv.mine.id)), &added)
	if added.Entry.By != srv.owner.id || added.Entry.Order != "" || added.Credit.Balance != 100 {
		t.Errorf("the owner's credit_add: %+v", added)
	}

	// Sales credits a payment once, by its order ID: a retry is the frame's, and after the frame forgot it, the
	// ledger's.
	params := fmt.Sprintf(`{"agent":%q,"units":40}`, srv.mine.id)
	first := srv.sales("agents.credit_add", params, "order-20261214-1")
	result(t, first, &added)
	if added.Entry.By != users.BySales || added.Entry.Order != "order-20261214-1" || added.Credit.Balance != 140 {
		t.Fatalf("sales' credit_add: %+v", added)
	}
	entry := added.Entry.ID
	result(t, srv.sales("agents.credit_add", params, "order-20261214-1"), &added)
	if added.Entry.ID != entry || added.Credit.Balance != 140 {
		t.Errorf("a retry: %+v", added)
	}
	if err := os.Remove(filepath.Join(srv.Dir, "requests.json")); err != nil {
		t.Fatal(err)
	}
	result(t, srv.sales("agents.credit_add", params, "order-20261214-1"), &added)
	if added.Entry.ID != entry || added.Credit.Balance != 140 {
		t.Errorf("the same order after the frame forgot it: %+v", added)
	}
	if resp := srv.sales("agents.credit_add", fmt.Sprintf(`{"agent":%q,"units":41}`, srv.mine.id), "order-x"); resp.Status != v1.StatusOK {
		t.Errorf("another order: %+v", resp)
	}
	// The same order for another agent: the frame refuses it while it keeps the request, and the credit after.
	other := fmt.Sprintf(`{"agent":%q,"units":40}`, srv.theirs.id)
	if resp := srv.sales("agents.credit_add", other, "order-20261214-1"); resp.Error != "request_id_used" {
		t.Errorf("the same order for another agent, kept by the frame: %+v", resp)
	}
	if err := os.Remove(filepath.Join(srv.Dir, "requests.json")); err != nil {
		t.Fatal(err)
	}
	if resp := srv.sales("agents.credit_add", other, "order-20261214-1"); resp.Error != "conflict" {
		t.Errorf("the same order for another agent: %+v", resp)
	}
	if resp := srv.sales("agents.credit_add", params, ""); resp.Error != "invalid" {
		t.Errorf("sales without an order: %+v", resp)
	}

	// An agent reads their own credit, and another agent's is not_found, as one that is not there (H5).
	result(t, srv.panel(srv.mine, "agents.credit_get", mine), &credit)
	if credit.Balance != 181 || credit.Agent != srv.mine.id {
		t.Errorf("the agent's own: %+v", credit)
	}
	for _, resp := range []v1.Response{
		srv.panel(srv.theirs, "agents.credit_get", mine),
		srv.panel(srv.theirs, "agents.credit_ledger", mine),
		srv.panel(srv.owner, "agents.credit_get", fmt.Sprintf(`{"agent":%q}`, srv.owner.id)),
	} {
		if resp.Code != "DRB-CRED-204" {
			t.Errorf("not the caller's, or not an agent: %+v", resp)
		}
	}
	var ledger v1.CreditLedger
	result(t, srv.panel(srv.mine, "agents.credit_ledger", fmt.Sprintf(`{"agent":%q,"per_page":2}`, srv.mine.id)), &ledger)
	if ledger.Total != 3 || ledger.Pages != 2 || len(ledger.Entries) != 2 || ledger.Entries[1].ID != entry {
		t.Errorf("the ledger, the latest first: %+v", ledger)
	}
	if resp := srv.panel(srv.mine, "agents.credit_add", params); resp.Code != code(t, "role_forbidden") {
		t.Errorf("an agent adds to their own credit: %+v", resp)
	}

	// The plans an agent sees are those opened for them, with their cost.
	var plans v1.Plans
	result(t, srv.panel(srv.mine, "plans.list", `{}`), &plans)
	if len(plans.Plans) != 1 || plans.Plans[0].ID != plan.ID || plans.Plans[0].Cost != 10 {
		t.Errorf("the agent's plans: %+v", plans)
	}
	result(t, srv.panel(srv.theirs, "plans.list", `{}`), &plans)
	if len(plans.Plans) != 0 {
		t.Errorf("another agent's plans: %+v", plans)
	}
	result(t, srv.panel(srv.owner, "plans.list", `{"kind":"addon"}`), &plans)
	if len(plans.Plans) != 1 || plans.Plans[0].Name != "Hidden" || plans.Plans[0].Cost != 0 {
		t.Errorf("the owner's add-ons: %+v", plans)
	}
	notFound(t, "a plan not opened", srv.panel(srv.theirs, "plans.get", fmt.Sprintf(`{"plan":%q}`, plan.ID)))
	var got v1.Plan
	result(t, srv.panel(srv.mine, "plans.get", fmt.Sprintf(`{"plan":%q}`, plan.ID)), &got)
	if got.Cost != 10 || got.Name != "Monthly" {
		t.Errorf("an opened plan: %+v", got)
	}
}

// insufficient_credit and agent_cap_reached are codes of the table, which the store's refusals answer.
func TestTheCreditRefusalsHaveTheirCodes(t *testing.T) {
	for err, want := range map[error]string{
		users.ErrInsufficientCredit: "DRB-CRED-301",
		users.ErrCapReached:         "DRB-CRED-302",
		users.ErrOrderUsed:          "DRB-CORE-202",
		users.ErrCreditFull:         "DRB-CORE-203",
	} {
		if resp := failure(fmt.Errorf("x: %w", err), v1.AreaCred, ""); resp.Code != want {
			t.Errorf("%v: %+v, want %s", err, resp, want)
		}
	}
}
