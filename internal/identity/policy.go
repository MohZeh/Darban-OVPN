package identity

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Channel is the way a request came in. Each check names it, so the machine interface (G8) and the bot's channel
// (G24) only pass it on.
type Channel string

const (
	// Root is root on this server: darban and darban-core over SSH. Its actor is no person.
	Root Channel = "root"
	// Panel is the web panel, through the core's socket (G8).
	Panel Channel = "panel"
	// Telegram is the bot, through SSH with a forced command (G8, G24).
	Telegram Channel = "telegram"
)

// Scope is the scope of the machine interface a verb needs (G8b): a channel's ceiling is a set of them.
type Scope string

const (
	ScopeRead     Scope = "read"
	ScopeManage   Scope = "manage"
	ScopeSettings Scope = "settings"
	ScopeNetwork  Scope = "network"
	ScopeAdmin    Scope = "admin"
)

// Access is how far a role reaches with a verb: not at all, only what the person owns, or everything.
type Access int

const (
	None Access = iota
	Own
	All
)

// Actor is who asks: a person by ID, or the service identity Sales, or neither on the Root channel.
type Actor struct {
	Person  string
	Service Role
}

// Request is what each check is given. Rechecked is set only by internal/auth, once the actor gave their password
// again in this request, with the current code when their TOTP is on: the verbs marked "recheck" need it on the
// panel. No JSON ever sets it: it has no JSON name, and a request of the machine interface (api/v1) has no such
// field, so a caller's "rechecked" is refused as an unknown key.
type Request struct {
	Channel   Channel
	Actor     Actor
	Rechecked bool `json:"-"`
}

// Decision is what the check allowed. Access Own means every object the handler reads or lists is limited to the
// person's own, and one they do not own is not_found (H5). Scope is for the channel's ceiling (G8b).
type Decision struct {
	Person *Person
	Role   Role
	Access Access
	Scope  Scope
}

// The refusals of the check, and of the rules of the directory. G8a gives each its DRB- code.
var (
	ErrUnknownVerb  = errors.New("unknown_verb")
	ErrNotBuilt     = errors.New("not_available")
	ErrForbidden    = errors.New("forbidden")
	ErrNotTelegram  = errors.New("never_from_telegram")
	ErrNotFound     = errors.New("not_found")
	ErrInvalid      = errors.New("invalid")
	ErrSelfRole     = errors.New("own_role")
	ErrLastOwner    = errors.New("last_owner")
	ErrTelegramUsed = errors.New("telegram_in_use")
	ErrPassword     = errors.New("weak_password")
	ErrRecheck      = errors.New("recheck_required")
)

// verb is one row of the table.
type verb struct {
	name  string
	group string
	scope Scope
	roles map[Role]Access
	// root: root may use it on the Root channel. noBot: never through Telegram, whatever the role or the ceiling.
	// botOnly: only through Telegram. recheck: on the panel, only with the password again (Request.Rechecked).
	root, noBot, botOnly, recheck bool
}

// v is a row: roles names each role that may use the verb, with ":own" when only on its own objects.
func v(name, group string, scope Scope, roles string, flags ...string) verb {
	row := verb{name: name, group: group, scope: scope, roles: map[Role]Access{}}
	for _, r := range strings.Fields(roles) {
		role, own := strings.CutSuffix(r, ":own")
		row.roles[Role(role)] = All
		if own {
			row.roles[Role(role)] = Own
		}
	}
	for _, f := range flags {
		switch f {
		case "root":
			row.root = true
		case "no-bot":
			row.noBot = true
		case "bot-only":
			row.botOnly = true
		case "recheck":
			row.recheck = true
		default:
			panic("identity: unknown flag " + f)
		}
	}
	return row
}

// The roles of the table, in short.
const (
	staff     = "owner operator"
	readers   = "owner operator viewer"
	ownReader = "owner operator viewer agent:own buyer:own"
	everyone  = "owner operator viewer agent buyer"
)

// table is every verb of issues #110 to #134 and #148, the group that builds it, and who may use it. It lives only
// here, and api/v1 has a request and a result type for each (a test there says so).
// Agents and buyers only read, and act on their own profiles; an agent also sells their own user (G23). Volume,
// duration, start and reset are for owners and operators only, always, as are group actions (G10).
var table = []verb{
	// G7: commands without the menu.
	v("status", "G7", ScopeRead, readers),
	v("users.expiring", "G7", ScopeRead, ownReader),
	v("users.add_days", "G7", ScopeManage, staff),
	v("users.add_volume", "G7", ScopeManage, staff),
	// G8: the machine interface.
	v("hello", "G8b", ScopeRead, everyone+" sales"),
	v("audit.list", "G8b", ScopeAdmin, staff),
	v("audit.get", "G8b", ScopeAdmin, staff),
	v("events.since", "G8c", ScopeRead, ownReader),
	v("sessions.list", "G8c", ScopeRead, ownReader),
	v("sessions.end", "G8c", ScopeManage, staff+" agent:own buyer:own"),
	v("shares.create", "G8c", ScopeManage, staff+" agent:own buyer:own"),
	v("shares.list", "G8c", ScopeRead, ownReader),
	v("shares.end", "G8c", ScopeManage, staff+" agent:own buyer:own"),
	// G10: renew, suspend, group actions.
	v("users.renew", "G10", ScopeManage, staff),
	v("users.suspend", "G10", ScopeManage, staff, "root"),
	v("users.resume", "G10", ScopeManage, staff, "root"),
	v("groups.suspend", "G10", ScopeManage, staff),
	v("groups.resume", "G10", ScopeManage, staff),
	v("groups.add_days", "G10", ScopeManage, staff),
	v("groups.add_volume", "G10", ScopeManage, staff),
	// G15: long-running jobs.
	v("jobs.list", "G15", ScopeRead, readers),
	v("jobs.get", "G15", ScopeRead, readers),
	// G16: plan, apply, confirm.
	v("settings.plan", "G16", ScopeNetwork, staff),
	v("settings.apply", "G16", ScopeNetwork, staff),
	v("settings.confirm", "G16", ScopeNetwork, staff),
	v("settings.pending", "G16", ScopeRead, readers),
	// The certificate that link_cert=letsencrypt then takes: what may change the certificate of the link page may get it.
	v("cert.get", "G16", ScopeNetwork, staff),
	// G17: every setting.
	v("settings.get", "G17", ScopeRead, readers),
	v("settings.set", "G17", ScopeSettings, staff),
	v("dns.lists", "G17", ScopeRead, readers),
	v("dns.refresh", "G17", ScopeSettings, staff),
	v("geo.refresh", "G17", ScopeSettings, staff),
	// G18: backup, restore, update.
	v("backup.now", "G18", ScopeAdmin, staff),
	v("backup.list", "G18", ScopeAdmin, staff),
	v("backup.download", "G18", ScopeAdmin, "owner"),
	v("backup.download_part", "G18", ScopeAdmin, "owner"),
	v("backup.set_key", "G18", ScopeAdmin, "owner", "no-bot", "recheck"),
	v("restore.upload_part", "G18", ScopeAdmin, "owner", "no-bot"),
	v("restore.upload", "G18", ScopeAdmin, "owner", "no-bot"),
	v("restore.preview", "G18", ScopeAdmin, "owner", "no-bot"),
	v("restore.run", "G18", ScopeAdmin, "owner", "no-bot"),
	v("restore.resume", "G18", ScopeAdmin, "owner", "no-bot"),
	v("restore.rollback", "G18", ScopeAdmin, "owner", "no-bot"),
	v("update.list", "G18", ScopeAdmin, staff),
	v("update.run", "G18", ScopeAdmin, "owner"),
	v("update.rollback", "G18", ScopeAdmin, "owner"),
	v("panel.update", "G18", ScopeAdmin, "owner"),
	v("crl.fix", "G18", ScopeAdmin, staff),
	// G19a: persons and roles.
	v("whoami", "G19a", ScopeRead, everyone+" sales"),
	v("persons.list", "G19a", ScopeRead, staff, "root"),
	v("persons.get", "G19a", ScopeRead, staff, "root"),
	v("persons.add", "G19a", ScopeAdmin, "owner", "no-bot", "recheck"),
	v("persons.set_role", "G19a", ScopeAdmin, "owner", "no-bot"),
	v("persons.disable", "G19a", ScopeAdmin, "owner", "no-bot"),
	v("persons.remove", "G19a", ScopeAdmin, "owner", "no-bot", "recheck"),
	v("persons.add_owner", "G19a", ScopeAdmin, "", "root", "no-bot"),
	v("persons.reset_password", "G19a", ScopeAdmin, "", "root", "no-bot"),
	v("persons.reset_2fa", "G19a", ScopeAdmin, "", "root", "no-bot"),
	// G19b: panel sign-in and the person's own account (internal/auth).
	v("auth.setup", "G19b", ScopeRead, everyone, "no-bot"),
	v("auth.login", "G19b", ScopeRead, everyone, "no-bot"),
	v("auth.logout", "G19b", ScopeRead, everyone, "no-bot"),
	v("account.sessions", "G19b", ScopeRead, everyone, "no-bot"),
	v("account.sessions_end", "G19b", ScopeRead, everyone, "no-bot"),
	v("account.password", "G19b", ScopeRead, everyone, "no-bot", "recheck"),
	v("account.totp_enroll", "G19b", ScopeRead, everyone, "no-bot", "recheck"),
	v("account.totp_confirm", "G19b", ScopeRead, everyone, "no-bot"),
	v("account.totp_disable", "G19b", ScopeRead, everyone, "no-bot", "recheck"),
	// G20: users and profiles. Root reaches them over SSH (darban-core users), as the menu does.
	v("users.list", "G20", ScopeRead, ownReader, "root"),
	v("users.get", "G20", ScopeRead, ownReader, "root"),
	// G23: an agent sells a user of their own, from a plan opened for them, and pays its cost (internal/users).
	v("users.create", "G20", ScopeManage, staff+" sales agent:own", "root"),
	v("users.rename", "G20", ScopeManage, staff, "root"),
	v("users.set_volume", "G20", ScopeManage, staff, "root"),
	v("users.set_duration", "G20", ScopeManage, staff, "root"),
	v("users.set_start", "G20", ScopeManage, staff, "root"),
	v("users.set_reset", "G20", ScopeManage, staff, "root"),
	v("profiles.rename", "G20", ScopeManage, staff+" agent:own buyer:own", "root"),
	v("profiles.add", "G20", ScopeManage, staff, "root"),
	v("profiles.revoke", "G20", ScopeManage, staff+" agent:own buyer:own", "root"),
	v("profiles.remove", "G20", ScopeManage, staff, "root"),
	v("profiles.download", "G20", ScopeRead, staff+" agent:own buyer:own"),
	v("plans.list", "G20", ScopeRead, readers+" agent:own", "root"),
	v("plans.get", "G20", ScopeRead, readers+" agent:own", "root"),
	v("plans.create", "G20", ScopeManage, staff, "root"),
	v("plans.update", "G20", ScopeManage, staff, "root"),
	v("plans.remove", "G20", ScopeManage, staff, "root"),
	// G21: usage.
	v("usage.server", "G21", ScopeRead, readers),
	v("usage.user", "G21", ScopeRead, ownReader),
	// G22: the overview.
	v("overview.addresses", "G22", ScopeRead, readers),
	v("overview.attention", "G22", ScopeRead, readers),
	v("overview.health", "G22", ScopeRead, readers),
	// G23: agent credit. An add-on to a user is how an agent adds volume or days, for units, once G23 opens it. Root
	// reaches the credit over SSH (darban-core users credit-get, ...), as it does the users.
	// An agent puts an add-on opened for them on their own user, and pays its cost (internal/users).
	v("users.addon", "G23", ScopeManage, staff+" sales agent:own", "root"),
	v("agents.credit_get", "G23", ScopeRead, staff+" agent:own", "root"),
	v("agents.credit_ledger", "G23", ScopeRead, staff+" agent:own", "root"),
	v("agents.credit_add", "G23", ScopeManage, "owner sales", "root"),
	v("agents.set_cap", "G23", ScopeManage, "owner", "root"),
	v("agents.set_plans", "G23", ScopeManage, "owner", "root"),
	// G24: the bot's channel. Sales creates buyers; a person links their own Telegram account from the panel.
	v("buyers.create", "G24", ScopeManage, "sales", "bot-only"),
	v("telegram.link", "G24", ScopeManage, "owner:own operator:own viewer:own agent:own", "no-bot"),
	v("telegram.bind", "G24", ScopeManage, "owner:own operator:own viewer:own agent:own", "bot-only"),
}

// built are the verbs with a handler. Each group adds its own; any other verb of the table is refused.
var built = map[string]bool{
	// G8b: the frame's own verbs, and the jobs it reads (G15).
	"hello": true, "audit.list": true, "audit.get": true, "jobs.list": true, "jobs.get": true,
	// G8c: OpenVPN's sessions, the share links and the events, through the node layer; and the status.
	"status": true, "events.since": true, "sessions.list": true, "sessions.end": true, "shares.create": true,
	"shares.list": true, "shares.end": true,
	"whoami": true, "persons.list": true, "persons.get": true, "persons.add": true, "persons.set_role": true,
	"persons.disable": true, "persons.remove": true, "persons.add_owner": true, "persons.reset_password": true,
	"persons.reset_2fa": true,
	// G19b.
	"auth.setup": true, "auth.login": true, "auth.logout": true, "account.sessions": true, "account.sessions_end": true,
	"account.password": true, "account.totp_enroll": true, "account.totp_confirm": true, "account.totp_disable": true,
	// G20. profiles.download comes with the files it hands out (G7, G8).
	"users.list": true, "users.get": true, "users.create": true, "users.rename": true, "users.set_volume": true,
	"users.set_duration": true, "users.set_start": true, "users.set_reset": true, "profiles.rename": true,
	"profiles.add": true, "profiles.revoke": true, "profiles.remove": true, "plans.list": true, "plans.get": true,
	"plans.create": true, "plans.update": true, "plans.remove": true,
	// G23: the agents' credit, an agent's sale (users.create, above) and the add-ons.
	"users.addon": true, "agents.credit_get": true, "agents.credit_ledger": true, "agents.credit_add": true, "agents.set_cap": true,
	"agents.set_plans": true,
	// G10: suspend and resume, and the group actions.
	"users.suspend": true, "users.resume": true, "groups.suspend": true, "groups.resume": true,
	"groups.add_days": true, "groups.add_volume": true,
	// G16 and G17: every setting, the changes of group 3 through plan, apply and confirm; the name lists and the jobs
	// that refresh the lists.
	"settings.plan": true, "settings.apply": true, "settings.confirm": true, "settings.pending": true, "cert.get": true,
	"settings.get": true, "settings.set": true, "dns.lists": true, "dns.refresh": true, "geo.refresh": true,
	// G18: the backups, their key, the blocklist, the restore, and the updates.
	"backup.now": true, "backup.list": true, "backup.download": true, "backup.download_part": true, "backup.set_key": true,
	"crl.fix": true, "restore.upload_part": true, "restore.upload": true, "restore.preview": true, "restore.run": true,
	"restore.resume": true, "restore.rollback": true, "update.list": true, "update.run": true, "update.rollback": true,
}

var byName = func() map[string]*verb {
	m := map[string]*verb{}
	for i := range table {
		if m[table[i].name] != nil {
			panic("identity: the verb " + table[i].name + " is in the table twice")
		}
		m[table[i].name] = &table[i]
	}
	return m
}()

// Verbs are the names of every verb of the table, sorted.
func Verbs() []string {
	names := make([]string, 0, len(table))
	for _, row := range table {
		names = append(names, row.name)
	}
	sort.Strings(names)
	return names
}

// policy is the table's answer for a role on a channel, whether the verb is built or not. Root is the Root channel's
// own actor: role is empty there.
func policy(role Role, name string, channel Channel) (Access, Scope, error) {
	row := byName[name]
	if row == nil {
		return None, "", fmt.Errorf("%w: %q", ErrUnknownVerb, name)
	}
	switch channel {
	case Root:
		if role != "" || !row.root {
			return None, "", ErrForbidden
		}
		return All, row.scope, nil
	case Panel:
		if row.botOnly || role == Sales {
			return None, "", ErrForbidden
		}
	case Telegram:
		if row.noBot {
			return None, "", ErrNotTelegram
		}
	default:
		return None, "", fmt.Errorf("%w: no channel %q", ErrForbidden, channel)
	}
	access := row.roles[role]
	if role == "" || access == None {
		return None, "", ErrForbidden
	}
	return access, row.scope, nil
}

// check is the one check every verb goes through, before its handler: the actor as the directory knows them now,
// their role, the channel, and whether the verb is built. A person who is not in d, or is disabled, may do nothing.
func check(d *directory, req Request, name string) (Decision, error) {
	var decision Decision
	switch {
	case req.Channel == Root:
		if req.Actor != (Actor{}) {
			return decision, ErrForbidden
		}
	case req.Actor.Service != "":
		if req.Actor.Service != Sales || req.Actor.Person != "" || req.Channel != Telegram {
			return decision, ErrForbidden
		}
		decision.Role = Sales
	default:
		p := d.find(req.Actor.Person)
		if p == nil || p.Disabled {
			return decision, ErrForbidden
		}
		decision.Person, decision.Role = p, p.Role
	}
	access, scope, err := policy(decision.Role, name, req.Channel)
	if err != nil {
		return Decision{}, err
	}
	if !built[name] {
		return Decision{}, fmt.Errorf("%w: %s comes with %s", ErrNotBuilt, name, byName[name].group)
	}
	if req.Channel == Panel && byName[name].recheck && !req.Rechecked {
		return Decision{}, fmt.Errorf("%w: %s needs the password again", ErrRecheck, name)
	}
	decision.Access, decision.Scope = access, scope
	return decision, nil
}

// ScopeOf is the scope a verb needs, for the ceiling of a channel (G8b); false for a verb not in the table.
func ScopeOf(name string) (Scope, bool) {
	if row := byName[name]; row != nil {
		return row.scope, true
	}
	return "", false
}

// Built reports whether a verb of the table has a handler in the core.
func Built(name string) bool { return built[name] }

// NeedsRecheck reports whether a verb needs the password again on the panel.
func NeedsRecheck(name string) bool { return byName[name] != nil && byName[name].recheck }

// allowed are the built verbs the decision's role may use on channel, sorted: what whoami returns.
func allowed(role Role, channel Channel) []string {
	var names []string
	for _, row := range table {
		if _, _, err := policy(role, row.name, channel); err == nil && built[row.name] {
			names = append(names, row.name)
		}
	}
	sort.Strings(names)
	return names
}
