package v1

// Persons, roles, sign-in and the person's own account: G19a and G19b (#129, #126). The shapes are those of
// internal/identity and internal/auth.

// The roles of a person.
const (
	RoleOwner    = "owner"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
)

// Person is one person of the identity directory: never a password hash, a TOTP secret or a sign-in code.
type Person struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
	Origin      string `json:"origin"`
	Version     uint64 `json:"version"`
	Created     int64  `json:"created"`
	HasPassword bool   `json:"has_password"`
	TOTP        bool   `json:"totp"`
}

// Me is whoami's result: the person and the role, both empty for a service; the program that asks, itself; and the verbs
// they may use, built, sorted. A console builds its menus from it.
type Me struct {
	Person  *Person  `json:"person,omitempty"`
	Program *Program `json:"program,omitempty"`
	Role    string   `json:"role"`
	Verbs   []string `json:"verbs"`
}

// Hello is hello's result: the contract's version, the core's, the verbs the caller may use now, and the program that
// asks, itself.
type Hello struct {
	API     string   `json:"api"`
	Version string   `json:"version"`
	Verbs   []string `json:"verbs"`
	Program *Program `json:"program,omitempty"`
}

// Persons is persons.list's result.
type Persons struct {
	Persons []Person `json:"persons"`
}

// PersonRef names one person.
type PersonRef struct {
	Person    string `json:"person"`
	IfVersion uint64 `json:"if_version,omitempty"`
}

// PersonsAddParams are persons.add's. A person added through a console has no password: SetupCode asks for a one-time
// first sign-in code (H7).
type PersonsAddParams struct {
	Name      string `json:"name"`
	Role      string `json:"role"`
	SetupCode bool   `json:"setup_code,omitempty"`
}

// PersonsAddOwnerParams are persons.add_owner's, root's over SSH: a password, or a first sign-in code.
type PersonsAddOwnerParams struct {
	Name      string `json:"name"`
	Password  string `json:"password,omitempty"`
	SetupCode bool   `json:"setup_code,omitempty"`
}

// SetupCode is a first sign-in code, shown once: only its hash is kept. Expires is in seconds since the epoch.
type SetupCode struct {
	Code    string `json:"code"`
	Expires int64  `json:"expires"`
}

// PersonAdded is the result of persons.add and persons.add_owner.
type PersonAdded struct {
	Person Person     `json:"person"`
	Setup  *SetupCode `json:"setup,omitempty"`
}

// PersonsSetRoleParams are persons.set_role's.
type PersonsSetRoleParams struct {
	PersonRef
	Role string `json:"role"`
}

// PersonsResetPasswordParams are persons.reset_password's, root's over SSH.
type PersonsResetPasswordParams struct {
	Person   string `json:"person"`
	Password string `json:"password"`
}

// AuthLoginParams are auth.login's. Channel and Address are the console's own connection's; X-Forwarded-For and
// X-Real-IP are never read (H8).
type AuthLoginParams struct {
	Person   string `json:"person"`
	Password string `json:"password"`
	Code     string `json:"code,omitempty"`
	Channel  string `json:"channel"`
	Address  string `json:"address"`
}

// AuthSetupParams are auth.setup's: the first sign-in, with the one-time code and the new password.
type AuthSetupParams struct {
	Code     string `json:"code"`
	Password string `json:"password"`
	Channel  string `json:"channel"`
	Address  string `json:"address"`
}

// Granted is a new core session: 30 minutes idle, 12 hours in all. The token is shown once.
type Granted struct {
	Session string `json:"session"`
	Token   string `json:"token"`
	Person  string `json:"person"`
	Expires int64  `json:"expires"`
}

// AccountSession is one of the caller's own sessions.
type AccountSession struct {
	ID      string `json:"id"`
	Channel string `json:"channel"`
	Address string `json:"address"`
	Created int64  `json:"created"`
	Seen    int64  `json:"seen"`
	Current bool   `json:"current"`
}

// AccountSessions is account.sessions's result, the latest used first.
type AccountSessions struct {
	Sessions []AccountSession `json:"sessions"`
}

// AccountSessionsEndParams are account.sessions_end's: one session by ID, or every other one.
type AccountSessionsEndParams struct {
	Session string `json:"session,omitempty"`
	Others  bool   `json:"others,omitempty"`
}

// Ended is how many sessions a verb ended.
type Ended struct {
	Ended int `json:"ended"`
}

// AccountPasswordParams are account.password's; the old password is the request's Recheck.
type AccountPasswordParams struct {
	NewPassword string `json:"new_password"`
}

// Enrolment is account.totp_enroll's result: the new secret, shown once, for the QR code. TOTP is on only after
// account.totp_confirm.
type Enrolment struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

// AccountTOTPConfirmParams are account.totp_confirm's: a code of the secret just enrolled.
type AccountTOTPConfirmParams struct {
	Code string `json:"code"`
}
