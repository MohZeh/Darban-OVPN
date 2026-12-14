package users

import (
	"fmt"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
)

// users.addon (G23, docs/design/agent-credit.md): an add-on plan on a user. It adds the plan's volume and days to the
// user's limits as they are under the users' lock, and its profiles, each the certificate of one more device, which
// the engine issued first. An agent puts an add-on opened for them on one of their own users, and pays its cost; the
// owner, operators and sales pay nothing. A user with no volume limit, or no time limit, has nothing to add it to.

// addon checks the add-on plan on u for d, as it is under the lock, and puts its volume and days on u. It returns
// the plan. A plan not opened for an agent is not_found, before anything of it is read.
func (s *Store) addon(d identity.Decision, u *User, plan string) (*Plan, error) {
	if d.Role == identity.Agent {
		f, err := s.loadCredit()
		if err != nil {
			return nil, err
		}
		if !f.opened(d.Person.ID, plan) {
			return nil, fmt.Errorf("%w: no such plan is opened for this agent", identity.ErrNotFound)
		}
	}
	p, err := s.plan(plan)
	if err != nil {
		return nil, err
	}
	if p.Kind != Addon {
		return nil, fmt.Errorf("%w: the plan is not an add-on", identity.ErrInvalid)
	}
	if p.Volume == 0 && p.Duration == 0 && p.Profiles == 0 {
		return nil, fmt.Errorf("%w: the add-on adds nothing", identity.ErrInvalid)
	}
	if p.Volume > 0 {
		if u.Volume == 0 {
			return nil, fmt.Errorf("%w: this user has no volume limit, so there is nothing to add the add-on's bytes to", identity.ErrInvalid)
		}
		if u.Volume+p.Volume > MaxVolume {
			return nil, fmt.Errorf("%w: a volume is at most %d bytes", identity.ErrInvalid, uint64(MaxVolume))
		}
		u.Volume += p.Volume
	}
	if p.Duration > 0 {
		if u.Duration == 0 {
			return nil, fmt.Errorf("%w: this user has no time limit, so there is nothing to add the add-on's days to", identity.ErrInvalid)
		}
		if u.Duration+p.Duration > MaxDays {
			return nil, fmt.Errorf("%w: a duration is at most %d days", identity.ErrInvalid, MaxDays)
		}
		u.Duration += p.Duration
	}
	if p.Profiles > 0 {
		if u.Status != Active {
			return nil, fmt.Errorf("%w: the user is %s, so no profile is added", ErrNotServable, u.Status)
		}
		if len(u.Profiles)+p.Profiles > MaxProfiles {
			return nil, fmt.Errorf("%w: a user has at most %d profiles", identity.ErrInvalid, MaxProfiles)
		}
	}
	return p, nil
}

// addonNames are the names the n profiles of an add-on get on u: the next of P1, P2..., in turn.
func addonNames(u *User, n int) []string {
	probe := *u
	probe.Profiles = append([]Profile{}, u.Profiles...)
	names := []string{}
	for range n {
		name := nextName(&probe)
		names = append(names, name)
		probe.Profiles = append(probe.Profiles, Profile{Name: name})
	}
	return names
}

// AddonCheck runs every check of Addon under the users' lock, and writes nothing: the names the add-on's profiles
// get, none for an add-on of volume or days. A caller that issues the certificates first asks it before, so a plan,
// a user or, for an agent, a balance the store refuses issues nothing. Addon checks it all again.
func (s *Store) AddonCheck(req identity.Request, user, plan string) ([]string, error) {
	var names []string
	err := s.write(req, "users.addon", func(d identity.Decision) error {
		u, err := s.user(d, user)
		if err != nil {
			return err
		}
		p, err := s.addon(d, u, plan)
		if err != nil {
			return err
		}
		if d.Role == identity.Agent {
			if _, _, err := s.charged(d, u, plan); err != nil {
				return err
			}
		}
		names = addonNames(u, p.Profiles)
		return nil
	})
	return names, err
}

// charged is what an agent's add-on takes for u: the credit as it is under the lock, repaired first, and the entry.
// An add-on makes no new user, so the cap does not refuse it.
func (s *Store) charged(d identity.Decision, u *User, plan string) (*creditFile, Entry, error) {
	f, err := s.loadCredit()
	if err != nil {
		return nil, Entry{}, err
	}
	if _, err := s.repair(f); err != nil {
		return nil, Entry{}, err
	}
	e, err := s.charge(f, d.Person.ID, u, plan, Addon, false)
	return f, e, err
}

// Addon is the verb users.addon: the add-on plan on the user, with profiles, the certificates the engine issued for
// it, exactly as many as the plan gives. For an agent the taken entry is written first, marked pending, then the index
// and the user, as a sale's. It returns the user, and the entry an agent paid with, nil when nobody paid.
func (s *Store) Addon(req identity.Request, user, plan string, profiles []NewProfile) (UserView, *Entry, error) {
	var out UserView
	var paid *Entry
	err := s.write(req, "users.addon", func(d identity.Decision) error {
		u, err := s.user(d, user)
		if err != nil {
			return err
		}
		p, err := s.addon(d, u, plan)
		if err != nil {
			return err
		}
		if len(profiles) != p.Profiles {
			return fmt.Errorf("%w: the add-on gives %d profiles, not %d", identity.ErrInvalid, p.Profiles, len(profiles))
		}
		ix, _, err := s.loadIndex()
		if err != nil {
			return err
		}
		now := s.now()
		for _, in := range profiles {
			if err := s.addProfile(ix, u, in, now); err != nil {
				return err
			}
		}
		changed(u)
		write := func() error {
			if len(profiles) > 0 {
				if err := s.saveIndex(ix); err != nil {
					return err
				}
			}
			return s.writeUser(u)
		}
		if d.Role == identity.Agent {
			f, e, err := s.charged(d, u, plan)
			if err != nil {
				return err
			}
			e, err = s.commit(f, e, u, write)
			if err != nil {
				return err
			}
			paid = &e
		} else if err := write(); err != nil {
			return err
		}
		out = u.view()
		return nil
	})
	return out, paid, err
}
