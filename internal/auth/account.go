package auth

import (
	"fmt"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
)

// ChangePassword is what account.password is given: the password again, the current code when TOTP is on, and the
// new password.
type ChangePassword struct {
	Recheck
	New string `json:"new_password"`
}

// Password is the verb account.password. The core refuses a short or common new password, and every other session
// of the person ends. The new password is hashed only after the old one is checked (B4-10).
func (s *Service) Password(in ChangePassword) (err error) {
	var cur Current
	defer func() { s.note("account.password", in.Channel, in.Address, cur.Person, cur.Session, err) }()
	if cur, err = s.Recheck(in.Recheck); err != nil {
		return err
	}
	hash, err := identity.HashPassword(in.New)
	if err != nil {
		return err
	}
	var seen string
	err = s.Identity.Account(cur.Request, "account.password", func(p *identity.Person) (bool, error) {
		p.Password = hash
		seen = stamp(p)
		return true, nil
	})
	if err != nil {
		return err
	}
	return s.keepOnly(cur, seen)
}

// Enrolment is a new TOTP secret, shown once, and the otpauth link of its QR code.
type Enrolment struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

// TOTPEnroll is the verb account.totp_enroll: a new secret, made and kept by the core, after the password and the
// current code when TOTP is on already. It signs in only once a code of it is confirmed (TOTPConfirm); until then a
// TOTP that is on keeps its old secret.
func (s *Service) TOTPEnroll(in Recheck) (out Enrolment, err error) {
	var cur Current
	defer func() { s.note("account.totp_enroll", in.Channel, in.Address, cur.Person, cur.Session, err) }()
	if cur, err = s.Recheck(in); err != nil {
		return out, err
	}
	secret, err := newSecret()
	if err != nil {
		return out, err
	}
	err = s.Identity.Account(cur.Request, "account.totp_enroll", func(p *identity.Person) (bool, error) {
		if p.TOTP != nil && p.TOTP.Active {
			p.TOTP.Pending = secret
		} else {
			p.TOTP = &identity.TOTP{Secret: secret}
		}
		out = Enrolment{Secret: secret, URI: totpURI(secret, p.Name)}
		return true, nil
	})
	return out, err
}

// Confirm is what account.totp_confirm is given: a code of the secret just enrolled.
type Confirm struct {
	Use
	Code string `json:"code"`
}

// TOTPConfirm is the verb account.totp_confirm: with a right code of the secret enrolled last, TOTP is on with that
// secret, and every other session of the person ends.
func (s *Service) TOTPConfirm(in Confirm) (err error) {
	var cur Current
	defer func() { s.note("account.totp_confirm", in.Channel, in.Address, cur.Person, cur.Session, err) }()
	if cur, err = s.checked(in.Use, "account.totp_confirm"); err != nil {
		return err
	}
	var seen string
	err = s.Identity.Account(cur.Request, "account.totp_confirm", func(p *identity.Person) (bool, error) {
		t := p.TOTP
		secret := ""
		switch {
		case t != nil && t.Pending != "":
			secret = t.Pending
		case t != nil && !t.Active:
			secret = t.Secret
		default:
			return false, fmt.Errorf("%w: no TOTP secret waits for a code", identity.ErrInvalid)
		}
		step, ok := checkCode(secret, in.Code, s.now(), 0)
		if !ok {
			return false, fmt.Errorf("%w: the code is not the secret's", ErrSignIn)
		}
		p.TOTP = &identity.TOTP{Secret: secret, Active: true, LastStep: max(step, t.LastStep)}
		seen = stamp(p)
		return true, nil
	})
	if err != nil {
		return err
	}
	return s.keepOnly(cur, seen)
}

// TOTPDisable is the verb account.totp_disable: after the password and the current code, TOTP is off, its secret
// gone, and every other session of the person ends.
func (s *Service) TOTPDisable(in Recheck) (err error) {
	var cur Current
	defer func() { s.note("account.totp_disable", in.Channel, in.Address, cur.Person, cur.Session, err) }()
	if cur, err = s.Recheck(in); err != nil {
		return err
	}
	var seen string
	err = s.Identity.Account(cur.Request, "account.totp_disable", func(p *identity.Person) (bool, error) {
		p.TOTP = nil
		seen = stamp(p)
		return true, nil
	})
	if err != nil {
		return err
	}
	return s.keepOnly(cur, seen)
}
