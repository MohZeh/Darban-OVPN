package v1

// The programs that use the machine interface: G24 (#134). docs/design/program-access.md has the rules.

// The kinds of a program.
const (
	ProgramService = "service" // it acts for itself: a shop, a bot
	ProgramConsole = "console" // it does nothing for itself: persons sign in through it
)

// The reach of a service.
const (
	ReachOwn = "own" // the users it made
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

// Program is one program: never its key, nor a hash of it. A console has no reach.
type Program struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Scopes   []string `json:"scopes"`
	Reach    string   `json:"reach,omitempty"`
	Disabled bool     `json:"disabled"`
	Created  int64    `json:"created"`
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
// has the scope read, which signing in needs.
type ProgramsAddParams struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Scopes []string `json:"scopes"`
	Reach  string   `json:"reach,omitempty"`
}

// ProgramsSetAccessParams are programs.set_access's: the scopes and the reach, each whole.
type ProgramsSetAccessParams struct {
	ProgramRef
	Scopes []string `json:"scopes"`
	Reach  string   `json:"reach,omitempty"`
}

// ProgramKeyed is the result of programs.add and programs.new_key: the program, and its key, shown this once and not
// kept.
type ProgramKeyed struct {
	Program Program `json:"program"`
	Key     string  `json:"key"`
}
