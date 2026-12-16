package users

// counts reports whether u counts as an active user at now: their time has not ended, and they hold a profile that is
// neither revoked nor removed. A suspended user counts: suspending is not ending, and a resume must not take an owner
// over a limit on their active users.
func counts(u *User, now int64) bool {
	if u.Duration > 0 && u.Started > 0 && u.Started+int64(u.Duration)*86400 <= now {
		return false
	}
	for _, p := range u.Profiles {
		if p.Status == ProfileActive {
			return true
		}
	}
	return false
}

// active is how many users that belong to owner count as active now; "" is the users that belong to nobody but the
// server. A user whose file cannot be read stops it: it cannot be told whose that user is. #134 limits it.
func (s *Store) active(owner string) (int, error) {
	all, damaged, err := s.all()
	if err != nil {
		return 0, err
	}
	if len(damaged) > 0 {
		_, err := s.readUser(damaged[0])
		return 0, err
	}
	now, n := s.now(), 0
	for _, u := range all {
		if u.Owner == owner && counts(u, now) {
			n++
		}
	}
	return n, nil
}
