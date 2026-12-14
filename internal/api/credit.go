package api

import (
	"fmt"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/users"
)

// The verbs of the agents' credit (G23, docs/design/agent-credit.md), and the plans as an agent sees them: each the
// store's own verb of internal/users, which runs the one check again under the users' lock and limits an agent to
// their own credit and the plans opened for them (H5). Nothing here touches OpenVPN or the CA.
func init() {
	for name, h := range map[string]Handler{
		"agents.credit_get":    creditGet,
		"agents.credit_ledger": creditLedger,
		"agents.credit_add":    creditAdd,
		"agents.set_cap":       setCap,
		"agents.set_plans":     setPlans,
		"plans.list":           plansList,
		"plans.get":            plansGet,
	} {
		handlers[name] = h
	}
}

func apiCredit(c users.CreditView) *v1.Credit {
	return &v1.Credit{Agent: c.Agent, Balance: c.Balance, Cap: c.Cap, ActiveUsers: c.ActiveUsers,
		Plans: append([]string{}, c.Plans...)}
}

func apiEntry(e users.Entry) v1.CreditEntry {
	return v1.CreditEntry{ID: e.ID, Time: e.Time, Agent: e.Agent, Kind: e.Kind, Units: e.Units, Plan: e.Plan,
		User: e.User, By: e.By, Order: e.Order}
}

func apiPlan(p users.Plan) v1.Plan {
	return v1.Plan{ID: p.ID, Name: p.Name, Kind: p.Kind, Version: p.Version, Created: p.Created, Volume: p.Volume,
		Duration: p.Duration, Reset: p.Reset, Start: p.Start, Profiles: p.Profiles, Cost: p.Cost}
}

// creditGet is the verb agents.credit_get.
func creditGet(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	agent := c.Params.(*v1.AgentRef).Agent
	out, err := h.Users.CreditGet(c.Request, agent)
	if err != nil {
		return Outcome{Target: agent}, err
	}
	return Outcome{Result: apiCredit(out), Target: agent}, nil
}

// creditLedger is the verb agents.credit_ledger.
func creditLedger(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	p := c.Params.(*v1.AgentsCreditLedgerParams)
	page, err := h.Users.CreditLedger(c.Request, p.Agent, p.Page, p.PerPage)
	if err != nil {
		return Outcome{Target: p.Agent}, err
	}
	out := v1.CreditLedger{Entries: []v1.CreditEntry{}, Total: page.Total, Page: page.Page, Pages: page.Pages}
	for _, e := range page.Entries {
		out.Entries = append(out.Entries, apiEntry(e))
	}
	return Outcome{Result: &out, Target: p.Agent}, nil
}

// creditAdd is the verb agents.credit_add. For sales the request's ID is the order ID of the payment, which the entry
// keeps for ever, so the same payment is credited once, also after the frame has forgotten the request.
func creditAdd(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	p := c.Params.(*v1.AgentsCreditAddParams)
	order := ""
	if c.Decision.Role == identity.Sales {
		order = c.RequestID
		if order == "" {
			return Outcome{Target: p.Agent}, fmt.Errorf("%w: sales adds units with the order ID of the payment as its "+
				"request_id", identity.ErrInvalid)
		}
	}
	e, credit, err := h.Users.CreditAdd(c.Request, p.Agent, p.Units, order)
	if err != nil {
		return Outcome{Target: p.Agent}, err
	}
	return Outcome{Result: &v1.CreditAdded{Entry: apiEntry(e), Credit: *apiCredit(credit)}, Target: p.Agent}, nil
}

// setCap is the verb agents.set_cap.
func setCap(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	p := c.Params.(*v1.AgentsSetCapParams)
	out, err := h.Users.SetCap(c.Request, p.Agent, p.Cap)
	if err != nil {
		return Outcome{Target: p.Agent}, err
	}
	return Outcome{Result: apiCredit(out), Target: p.Agent}, nil
}

// setPlans is the verb agents.set_plans.
func setPlans(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	p := c.Params.(*v1.AgentsSetPlansParams)
	if p.Plans == nil {
		return Outcome{Target: p.Agent}, fmt.Errorf("%w: plans is a list, empty for none", identity.ErrInvalid)
	}
	out, err := h.Users.SetPlans(c.Request, p.Agent, p.Plans)
	if err != nil {
		return Outcome{Target: p.Agent}, err
	}
	return Outcome{Result: apiCredit(out), Target: p.Agent}, nil
}

// plansList is the verb plans.list: every plan, or for an agent the plans opened for them, each with its cost.
func plansList(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	kind := c.Params.(*v1.PlansListParams).Kind
	if kind != "" && kind != v1.PlanBase && kind != v1.PlanAddon {
		return Outcome{}, fmt.Errorf("%w: no kind of plan %q", identity.ErrInvalid, kind)
	}
	list, err := h.Users.Plans(c.Request)
	if err != nil {
		return Outcome{}, err
	}
	out := v1.Plans{Plans: []v1.Plan{}}
	for _, p := range list {
		if kind == "" || p.Kind == kind {
			out.Plans = append(out.Plans, apiPlan(p))
		}
	}
	return Outcome{Result: &out}, nil
}

// plansGet is the verb plans.get.
func plansGet(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	id := c.Params.(*v1.PlanRef).Plan
	p, err := h.Users.GetPlan(c.Request, id)
	if err != nil {
		return Outcome{Target: id}, err
	}
	out := apiPlan(p)
	return Outcome{Result: &out, Target: id}, nil
}
