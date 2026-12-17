package v1

// The programs that use the machine interface: G24 (#134). docs/design/program-access.md has the rules.

// The kinds of a program.
const (
	ProgramService = "service" // it acts for itself: a shop, a bot
	ProgramConsole = "console" // it does nothing for itself: persons sign in through it
)

// The reach of a service.
const (
	ReachOwn = "own" // its own users
	ReachAll = "all"
)

// The scopes of a program.
const (
	ScopeRead     = "read"
	ScopeManage   = "manage"
	ScopeSettings = "settings"
	ScopeNetwork  = "network"
	ScopeAdmin    = "admin"
)

// ProgramKey is how a program says who it is, with every request over the socket: its key, "drbp_" and 43 letters.
type ProgramKey struct {
	Key string `json:"key"`
}

// Program is one program: never its key, nor a hash of it. A console has no reach and no
// MaxUsers.
//
// MaxUsers is the most active users a service may have, left out for no cap. ActiveUsers is how many it has now: a user
// whose time has not ended, with a profile that is not revoked, suspended or not. Only programs.get, and whoami of the
// service itself, give it, and it is left out when the core cannot tell.
type Program struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Scopes      []string `json:"scopes"`
	Reach       string   `json:"reach,omitempty"`
	MaxUsers    int      `json:"max_users,omitempty"`
	ActiveUsers *int     `json:"active_users,omitempty"`
	Disabled    bool     `json:"disabled"`
	Created     int64    `json:"created"`
}

// Programs is programs.list's result, in the order of the names.
type Programs struct {
	Programs []Program `json:"programs"`
}

// ProgramRef names one program.
type ProgramRef struct {
	Program string `json:"program"`
}

// ProgramsAddParams are programs.add's. The kind never changes afterwards. A service has a reach; a console has none, and
// has the scope read, which signing in needs. MaxUsers is a service's alone, 0 or left out for no cap.
type ProgramsAddParams struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Scopes   []string `json:"scopes"`
	Reach    string   `json:"reach,omitempty"`
	MaxUsers int      `json:"max_users,omitempty"`
}

// ProgramsSetAccessParams are programs.set_access's: the scopes, the reach and the cap, each whole: left out, MaxUsers is
// no cap. A cap lower than the users the service has cuts nobody off.
type ProgramsSetAccessParams struct {
	ProgramRef
	Scopes   []string `json:"scopes"`
	Reach    string   `json:"reach,omitempty"`
	MaxUsers int      `json:"max_users,omitempty"`
}

// ProgramKeyed is the result of programs.add and programs.new_key: the program, and its key, shown this once and not
// kept.
type ProgramKeyed struct {
	Program Program `json:"program"`
	Key     string  `json:"key"`
}
