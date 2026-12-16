package api

import (
	"fmt"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/users"
)

// The plans as the store holds them (G20): plans.list and plans.get, each the store's own verb of internal/users, which
// runs the one check again under the users' lock. Nothing here touches OpenVPN or the CA.
func init() {
	handlers["plans.list"] = plansList
	handlers["plans.get"] = plansGet
}

func apiPlan(p users.Plan) v1.Plan {
	return v1.Plan{ID: p.ID, Name: p.Name, Kind: p.Kind, Version: p.Version, Created: p.Created, Volume: p.Volume,
		Duration: p.Duration, Reset: p.Reset, Start: p.Start, Profiles: p.Profiles}
}

// plansList is the verb plans.list: every plan, or those of one kind.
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
