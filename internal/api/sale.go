package api

import (
	"fmt"
	"strconv"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/users"
)

// users.create (G20, and an agent's sale of G23, docs/design/agent-credit.md): darban user create, the action the menu
// runs, under the CA lock. It is run for the caller (--caller), so the users' store checks again, under its lock, what
// this caller may make: sales only a buyer's user; an agent only their own, from a plan opened for them, paid from their
// credit before the user is written. A refusal of the credit is answered before any certificate is issued; a
// certificate signed whose issue then failed is partial, never failed, and nobody pays for it.
func init() {
	handlers["users.create"] = usersCreate
}

// callerOf is the --caller of a request: who the check saw.
func callerOf(r identity.Request) (string, error) {
	switch {
	case r.Channel == identity.Root:
		return "root", nil
	case r.Actor.Service == identity.Sales:
		return "sales", nil
	case (r.Channel == identity.Panel || r.Channel == identity.Telegram) && identity.ValidID(r.Actor.Person):
		return string(r.Channel) + ":" + r.Actor.Person, nil
	}
	return "", fmt.Errorf("%w: no caller darban can be told of", ErrInternal)
}

// usersCreate is the verb users.create. The user is made with its first profile; each further one is darban profile
// add, as profiles.add does, and one that could not be added is partial. An agent gives as many profiles as their
// plan's user starts with, at most.
func usersCreate(s *Service, c *Call) (Outcome, error) {
	h, err := s.host()
	if err != nil {
		return Outcome{}, err
	}
	p := c.Params.(*v1.UsersCreateParams)
	profiles := p.Profiles
	if len(profiles) == 0 {
		profiles = []v1.NewProfile{{}}
	}
	most := users.MaxProfiles
	if c.Decision.Role == identity.Agent {
		if p.Plan == "" {
			return Outcome{}, fmt.Errorf("%w: an agent sells a user from a plan opened for them", identity.ErrInvalid)
		}
		// plans.get as the agent: a plan not opened for them is not_found.
		plan, err := h.Users.GetPlan(c.Request, p.Plan)
		if err != nil {
			return Outcome{Target: p.Plan}, err
		}
		most = max(plan.Profiles, 1)
	}
	if len(profiles) > most {
		return Outcome{}, fmt.Errorf("%w: at most %d profiles", identity.ErrInvalid, most)
	}
	opts, err := createOptions(c, p, profiles[0])
	if err != nil {
		return Outcome{}, err
	}
	partial, records, err := h.darban("user", "create", opts, p.Name)
	if err != nil {
		return Outcome{}, err
	}
	id := ""
	for _, r := range records {
		if r.Kind == "user" && r.Fields["id"] != nil && r.Fields["event"] != nil && *r.Fields["event"] == "created" {
			id = *r.Fields["id"]
		}
	}
	if id == "" {
		// A certificate may be signed, and no user made for it: the partial says which. Without one, what was done
		// is not known.
		if len(partial) == 0 {
			partial = unknownEffect("darban user create made no user and did not say why")
		}
		return Outcome{Result: &v1.User{Name: p.Name, Profiles: []v1.Profile{}}, Partial: partial}, nil
	}
	for i, more := range profiles[1:] {
		args := []string{id}
		if more.Name != "" {
			args = append(args, more.Name)
		}
		left, _, err := h.darban("profile", "add", nil, args...)
		if err != nil {
			left = []v1.Partial{{What: "profile", ID: id, Detail: fmt.Sprintf("the user is made, but profile %d of %d "+
				"could not be added (%v): add it with profiles.add", i+2, len(profiles), err)}}
		}
		partial = append(partial, left...)
	}
	now, partial := h.userAfter(c, id, partial)
	return Outcome{Result: now, Partial: partial, Target: id}, nil
}

// createOptions are the options of darban user create for p: the caller, then what the request gives. A value darban
// would refuse as a usage error is invalid here, before anything is run.
func createOptions(c *Call, p *v1.UsersCreateParams, first v1.NewProfile) ([]string, error) {
	caller, err := callerOf(c.Request)
	if err != nil {
		return nil, err
	}
	opts := []string{"--caller", caller}
	add := func(name, value string) { opts = append(opts, "--"+name, value) }
	if p.Owner != "" {
		if !identity.ValidID(p.Owner) {
			return nil, fmt.Errorf("%w: the owner is not a person's ID", identity.ErrInvalid)
		}
		add("owner", p.Owner)
	}
	if p.Plan != "" {
		if !users.ValidID(p.Plan) {
			return nil, fmt.Errorf("%w: not a plan's ID", identity.ErrInvalid)
		}
		add("plan", p.Plan)
	}
	if p.Volume != nil {
		if *p.Volume > users.MaxVolume {
			return nil, fmt.Errorf("%w: a volume is at most %d bytes", identity.ErrInvalid, uint64(users.MaxVolume))
		}
		add("volume", strconv.FormatUint(*p.Volume, 10))
	}
	if p.Duration != nil {
		if *p.Duration < 0 || *p.Duration > users.MaxDays {
			return nil, fmt.Errorf("%w: a duration is 0 to %d days", identity.ErrInvalid, users.MaxDays)
		}
		add("days", strconv.Itoa(*p.Duration))
	}
	switch p.Reset {
	case "":
	case users.ResetNever, users.Reset30:
		add("reset", p.Reset)
	default:
		return nil, fmt.Errorf("%w: reset is %s or %s", identity.ErrInvalid, users.ResetNever, users.Reset30)
	}
	switch p.Start {
	case "":
	case users.StartFirst, users.StartCreated:
		add("start", p.Start)
	default:
		return nil, fmt.Errorf("%w: start is %s or %s", identity.ErrInvalid, users.StartFirst, users.StartCreated)
	}
	if first.Name != "" {
		add("profile-name", first.Name)
	}
	return opts, nil
}
