package identity

import (
	"errors"
	"sort"
	"strings"
	"testing"
)

// classes say again, apart from the table, who may use each verb of issues #110 to #134 and #148, from the issues
// and the owner's decisions. Each verb is in exactly one class.
var classes = map[string][]string{
	// Root's own, on the Root channel only.
	"root": {"persons.add_owner", "persons.reset_password", "persons.reset_2fa"},
	// Owners and operators read the persons; root too.
	"staff-read-root": {"persons.list", "persons.get"},
	// Owners only.
	"owner": {"persons.add", "persons.set_role", "persons.disable", "persons.remove", "backup.download",
		"backup.download_part", "backup.set_key",
		"restore.upload_part", "restore.upload", "restore.preview", "restore.run", "restore.resume", "restore.rollback", "update.run",
		"update.rollback", "panel.update", "agents.set_cap", "agents.set_plans"},
	"owner+sales": {"agents.credit_add"},
	// Owners and operators only, always: the volume, duration, start and reset setters and the group actions among them.
	"staff": {"users.add_days", "users.add_volume", "audit.list", "audit.get", "users.renew", "users.suspend",
		"users.resume", "groups.suspend", "groups.resume", "groups.add_days", "groups.add_volume", "settings.plan",
		"settings.apply", "settings.confirm", "cert.get", "settings.set", "dns.refresh", "geo.refresh", "backup.now", "backup.list",
		"update.list", "crl.fix", "users.rename", "users.set_volume", "users.set_duration", "users.set_start",
		"users.set_reset", "profiles.add", "profiles.remove", "plans.create", "plans.update", "plans.remove"},
	// G23: an agent sells their own user, and puts an add-on on them.
	"staff+sales+agent-own": {"users.create", "users.addon"},
	// Owners, operators and viewers read.
	"readers": {"status", "jobs.list", "jobs.get", "settings.pending", "settings.get", "dns.lists", "usage.server",
		"overview.addresses", "overview.attention", "overview.health"},
	"readers+agent-own": {"plans.list", "plans.get"},
	// Read by staff and viewers; agents and buyers read their own.
	"own-reader": {"users.expiring", "events.since", "sessions.list", "shares.list", "users.list", "users.get",
		"usage.user"},
	// Actions on a profile: staff on all, agents and buyers on their own.
	"own-action": {"sessions.end", "shares.create", "shares.end", "profiles.rename", "profiles.revoke",
		"profiles.download"},
	"agent-credit": {"agents.credit_get", "agents.credit_ledger"},
	"everyone":     {"hello", "whoami"},
	// A person's own sign-in and account: never through Telegram.
	"self": {"auth.setup", "auth.login", "auth.logout", "account.sessions", "account.sessions_end", "account.password",
		"account.totp_enroll", "account.totp_confirm", "account.totp_disable"},
	"telegram-link": {"telegram.link"},
	"telegram-bind": {"telegram.bind"},
	"sales-bot":     {"buyers.create"},
}

// rootUsers are the verbs of users, profiles, plans and the agents' credit that root uses over SSH (G20, G23):
// darban-core users, as the menu does. profiles.download is not one: it hands out a file, and comes with G7 and G8.
var rootUsers = map[string]bool{"agents.credit_get": true, "agents.credit_ledger": true, "agents.credit_add": true,
	"agents.set_cap": true, "agents.set_plans": true, "users.addon": true, "users.suspend": true, "users.resume": true, "users.list": true, "users.get": true, "users.create": true, "users.rename": true,
	"users.set_volume": true, "users.set_duration": true, "users.set_start": true, "users.set_reset": true,
	"profiles.rename": true, "profiles.add": true, "profiles.revoke": true, "profiles.remove": true,
	"plans.list": true, "plans.get": true, "plans.create": true, "plans.update": true, "plans.remove": true}

// neverFromTelegram is the list of G8: restore, account actions, persons and roles, and the backup key, whatever the
// role and the ceiling; and root's own verbs, and linking Telegram, which is done from the panel.
func neverFromTelegram(verb string) bool {
	for _, prefix := range []string{"restore.", "account.", "auth.", "persons."} {
		if strings.HasPrefix(verb, prefix) && verb != "persons.list" && verb != "persons.get" {
			return true
		}
	}
	return verb == "backup.set_key" || verb == "telegram.link"
}

// want is the answer the classes give: root is the empty role.
func want(class string, role Role, verb string, ch Channel) Access {
	if ch == Root {
		if role == "" && (class == "root" || class == "staff-read-root" || rootUsers[verb]) {
			return All
		}
		return None
	}
	if ch != Panel && ch != Telegram || role == "" {
		return None
	}
	if ch == Telegram && neverFromTelegram(verb) {
		return None
	}
	if role == Sales && ch != Telegram {
		return None
	}
	in := func(roles ...Role) bool {
		for _, r := range roles {
			if r == role {
				return true
			}
		}
		return false
	}
	switch class {
	case "staff-read-root", "staff":
		if in(Owner, Operator) {
			return All
		}
	case "owner":
		if in(Owner) {
			return All
		}
	case "owner+sales":
		if in(Owner, Sales) {
			return All
		}
	case "staff+sales":
		if in(Owner, Operator, Sales) {
			return All
		}
	case "staff+sales+agent-own":
		if in(Owner, Operator, Sales) {
			return All
		}
		if in(Agent) {
			return Own
		}
	case "readers":
		if in(Owner, Operator, Viewer) {
			return All
		}
	case "readers+agent-own":
		if in(Owner, Operator, Viewer) {
			return All
		}
		if in(Agent) {
			return Own
		}
	case "own-reader":
		if in(Owner, Operator, Viewer) {
			return All
		}
		if in(Agent, Buyer) {
			return Own
		}
	case "own-action":
		if in(Owner, Operator) {
			return All
		}
		if in(Agent, Buyer) {
			return Own
		}
	case "agent-credit":
		if in(Owner, Operator) {
			return All
		}
		if in(Agent) {
			return Own
		}
	case "everyone":
		if in(Owner, Operator, Viewer, Agent, Buyer, Sales) {
			return All
		}
	case "self":
		if in(Owner, Operator, Viewer, Agent, Buyer) {
			return All
		}
	case "telegram-link":
		if in(Owner, Operator, Viewer, Agent) && ch == Panel {
			return Own
		}
	case "telegram-bind":
		if in(Owner, Operator, Viewer, Agent) && ch == Telegram {
			return Own
		}
	case "sales-bot":
		if in(Sales) && ch == Telegram {
			return All
		}
	}
	return None
}

func TestTheTableNamesEveryVerbOnce(t *testing.T) {
	var named []string
	seen := map[string]string{}
	for class, verbs := range classes {
		for _, verb := range verbs {
			if earlier, twice := seen[verb]; twice {
				t.Errorf("%s is in the classes %s and %s", verb, earlier, class)
			}
			seen[verb] = class
			named = append(named, verb)
		}
	}
	sort.Strings(named)
	if got := Verbs(); strings.Join(got, " ") != strings.Join(named, " ") {
		t.Errorf("the table has\n%v\nthe issues name\n%v", got, named)
	}
}

// TestEveryRoleVerbAndChannel is the table of tests of every role × verb × channel.
func TestEveryRoleVerbAndChannel(t *testing.T) {
	roles := []Role{"", Owner, Operator, Viewer, Agent, Buyer, Sales, "admin"}
	channels := []Channel{Root, Panel, Telegram, "web"}
	for class, verbs := range classes {
		for _, verb := range verbs {
			for _, role := range roles {
				for _, ch := range channels {
					wanted := want(class, role, verb, ch)
					got, scope, err := policy(role, verb, ch)
					if got != wanted || (err == nil) != (wanted != None) {
						t.Errorf("%s by %q on %s: got %v (%v), want %v", verb, role, ch, got, err, wanted)
					}
					if err == nil && scope == "" {
						t.Errorf("%s has no scope", verb)
					}
					if ch == Telegram && neverFromTelegram(verb) && role != "" && !errors.Is(err, ErrNotTelegram) {
						t.Errorf("%s by %q through Telegram: %v, want never_from_telegram", verb, role, err)
					}
				}
			}
		}
	}
}

// The owner's rules, each said once more on its own.
func TestRulesOfTheTable(t *testing.T) {
	// hello, whoami, sign-in and the account reach no object of anyone: each acts on the caller alone, whatever the
	// role, so All there is no more than their own.
	self := func(name string) bool {
		return name == "hello" || name == "whoami" || strings.HasPrefix(name, "auth.") || strings.HasPrefix(name, "account.")
	}
	for _, row := range table {
		for role, access := range row.roles {
			if (role == Agent || role == Buyer) && access == All && !self(row.name) {
				t.Errorf("%s gives %s more than their own", row.name, role)
			}
			if (role == Agent || role == Buyer) && row.scope != ScopeRead && !strings.HasPrefix(row.name, "profiles.") &&
				!strings.HasPrefix(row.name, "account.") && !strings.HasPrefix(row.name, "auth.") &&
				!strings.HasPrefix(row.name, "telegram.") && row.name != "sessions.end" && row.name != "shares.create" &&
				row.name != "shares.end" && !(role == Agent && (row.name == "users.create" || row.name == "users.addon")) {
				t.Errorf("%s may only read and act on their own profiles, and an agent sell (G23), not %s", role, row.name)
			}
			if role != Owner && strings.HasPrefix(row.name, "persons.") && row.scope != ScopeRead {
				t.Errorf("only an owner changes persons and roles, not %s through %s", role, row.name)
			}
			if role != Owner && role != Operator && role != Sales &&
				(strings.HasPrefix(row.name, "groups.") || strings.HasPrefix(row.name, "users.set_") ||
					row.name == "users.add_days" || row.name == "users.add_volume") {
				t.Errorf("%s is for owners and operators only, not %s", row.name, role)
			}
		}
		if row.root && !strings.HasPrefix(row.name, "persons.") && !rootUsers[row.name] {
			t.Errorf("root's commands over SSH are the persons' and the users', not %s", row.name)
		}
	}
	// The password again, with the current code when TOTP is on, for exactly these (#126); every other verb needs
	// only the session.
	rechecked := []string{}
	for _, row := range table {
		if row.recheck {
			rechecked = append(rechecked, row.name)
		}
	}
	sort.Strings(rechecked)
	if got, want := strings.Join(rechecked, " "), "account.password account.totp_disable account.totp_enroll "+
		"backup.set_key persons.add persons.remove"; got != want {
		t.Errorf("the verbs that need the password again are %q, want %q", got, want)
	}
	if _, _, err := policy(Owner, "persons.set_role", Panel); err != nil {
		t.Errorf("an owner sets a role in the panel: %v", err)
	}
	for _, role := range []Role{Operator, Viewer, Agent, Buyer, Sales, ""} {
		for _, ch := range []Channel{Panel, Telegram, Root} {
			if _, _, err := policy(role, "persons.set_role", ch); err == nil {
				t.Errorf("%q sets a role on %s", role, ch)
			}
		}
	}
}

func TestUnknownVerbAndChannel(t *testing.T) {
	if _, _, err := policy(Owner, "users.delete_all", Panel); !errors.Is(err, ErrUnknownVerb) {
		t.Errorf("an unknown verb: %v", err)
	}
	if _, _, err := policy(Owner, "whoami", "ssh"); !errors.Is(err, ErrForbidden) {
		t.Errorf("an unknown channel: %v", err)
	}
}
