package v1

// Persons, roles, sign-in and the person's own account: G19a, G19b, G23, G24 (#129, #126, #133, #134). The shapes
// are those of internal/identity and internal/auth.

// Roles, and the service identity sales, which is no person.
const (
	RoleOwner    = "owner"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
	RoleAgent    = "agent"
	RoleBuyer    = "buyer"
	RoleSales    = "sales"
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
	Telegram    int64  `json:"telegram,omitempty"`
}

// Me is whoami's result: the person, or none for root and sales, the role, and the verbs the role may use on this
// channel, built, sorted. The panel and the bot build their menus from it.
type Me struct {
	Person *Person  `json:"person,omitempty"`
	Role   string   `json:"role"`
	Verbs  []string `json:"verbs"`
}

// Hello is hello's result: the contract's version, the core's, and every verb the core has built.
type Hello struct {
	API     string   `json:"api"`
	Version string   `json:"version"`
	Verbs   []string `json:"verbs"`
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

// PersonsAddParams are persons.add's. A person added from the panel has no password: SetupLink asks for a one-time
// first sign-in code (H7).
type PersonsAddParams struct {
	Name      string `json:"name"`
	Role      string `json:"role"`
	Telegram  int64  `json:"telegram,omitempty"`
	SetupLink bool   `json:"setup_link,omitempty"`
}

// PersonsAddOwnerParams are persons.add_owner's, root's over SSH: a password, or a first sign-in code.
type PersonsAddOwnerParams struct {
	Name      string `json:"name"`
	Password  string `json:"password,omitempty"`
	SetupLink bool   `json:"setup_link,omitempty"`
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

// AuthLoginParams are auth.login's. Channel and Address are the panel's own connection's; X-Forwarded-For and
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

// AgentRef names one agent.
type AgentRef struct {
	Agent string `json:"agent"`
}

// Credit is an agent's credit (G23): the balance in units, the optional cap on active users, how many are active,
// and the plans opened for them.
type Credit struct {
	Agent       string   `json:"agent"`
	Balance     int      `json:"balance"`
	Cap         *int     `json:"cap"`
	ActiveUsers int      `json:"active_users"`
	Plans       []string `json:"plans"`
}

// AgentsCreditLedgerParams are agents.credit_ledger's: one agent's entries, the latest first, paged.
type AgentsCreditLedgerParams struct {
	AgentRef
	Page    int `json:"page,omitempty"`
	PerPage int `json:"per_page,omitempty"`
}

// Credit entry kinds.
const (
	CreditKindAdded    = "added"
	CreditKindTaken    = "taken"
	CreditKindReversed = "reversed"
)

// CreditEntry is one change of a balance. By is the person, or "sales"; Order is the order ID of sales.
type CreditEntry struct {
	ID    string `json:"id"`
	Time  int64  `json:"time"`
	Agent string `json:"agent"`
	Kind  string `json:"kind"`
	Units int    `json:"units"`
	Plan  string `json:"plan,omitempty"`
	User  string `json:"user,omitempty"`
	By    string `json:"by"`
	Order string `json:"order,omitempty"`
}

// CreditLedger is agents.credit_ledger's result.
type CreditLedger struct {
	Entries []CreditEntry `json:"entries"`
	Total   int           `json:"total"`
	Page    int           `json:"page"`
	Pages   int           `json:"pages"`
}

// AgentsCreditAddParams are agents.credit_add's: units added. For sales the request's ID is the order ID.
type AgentsCreditAddParams struct {
	AgentRef
	Units int `json:"units"`
}

// CreditAdded is agents.credit_add's result: the entry and the credit after it.
type CreditAdded struct {
	Entry  CreditEntry `json:"entry"`
	Credit Credit      `json:"credit"`
}

// AgentsSetCapParams are agents.set_cap's: null for no cap.
type AgentsSetCapParams struct {
	AgentRef
	Cap *int `json:"cap"`
}

// AgentsSetPlansParams are agents.set_plans's: the plans, base and add-on, the agent may sell.
type AgentsSetPlansParams struct {
	AgentRef
	Plans []string `json:"plans"`
}

// BuyersCreateParams are buyers.create's, sales' only: a buyer on their first message, by the numeric from.id.
type BuyersCreateParams struct {
	Telegram int64  `json:"telegram"`
	Name     string `json:"name"`
}

// TelegramLink is telegram.link's result: the one-time t.me link, valid for 10 minutes and usable once.
type TelegramLink struct {
	URL     string `json:"url"`
	Expires int64  `json:"expires"`
}

// TelegramBindParams are telegram.bind's, the bot's only: the code of the link, and the numeric from.id of the
// account that opened it, never a username.
type TelegramBindParams struct {
	Code     string `json:"code"`
	Telegram int64  `json:"telegram"`
}
