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
		"update.rollback"},
	// Owners and operators only, always: the volume, duration, start and reset setters and the group actions among them.
	"staff": {"users.add_days", "users.add_volume", "audit.list", "audit.get", "users.renew", "users.suspend",
		"users.resume", "groups.suspend", "groups.resume", "groups.add_days", "groups.add_volume", "settings.plan",
		"settings.apply", "settings.confirm", "cert.get", "settings.set", "dns.refresh", "geo.refresh", "backup.now", "backup.list",
		"update.list", "crl.fix", "users.rename", "users.set_volume", "users.set_duration", "users.set_start",
		"users.set_reset", "profiles.add", "profiles.remove", "plans.create", "plans.update", "plans.remove",
		"users.create", "users.addon", "sessions.end", "shares.create", "shares.end", "profiles.rename", "profiles.revoke",
		"profiles.download"},
	// Owners, operators and viewers read.
	"readers": {"status", "jobs.list", "jobs.get", "settings.pending", "settings.get", "dns.lists", "usage.server",
		"overview.addresses", "overview.attention", "overview.health", "plans.list", "plans.get", "users.expiring",
		"events.since", "sessions.list", "shares.list", "users.list", "users.get", "usage.user"},
	"everyone": {"hello", "whoami"},
	// A person's own sign-in and account.
	"self": {"auth.setup", "auth.login", "auth.logout", "account.sessions", "account.sessions_end", "account.password",
		"account.totp_enroll", "account.totp_confirm", "account.totp_disable"},
}

// rootUsers are the verbs of users, profiles and plans that root uses over SSH (G20, G23):
// darban-core users, as the menu does. profiles.download is not one: it hands out a file, and comes with G7 and G8.
var rootUsers = map[string]bool{"users.addon": true, "users.suspend": true, "users.resume": true, "users.list": true, "users.get": true, "users.create": true, "users.rename": true,
	"users.set_volume": true, "users.set_duration": true, "users.set_start": true, "users.set_reset": true,
	"profiles.rename": true, "profiles.add": true, "profiles.revoke": true, "profiles.remove": true,
	"plans.list": true, "plans.get": true, "plans.create": true, "plans.update": true, "plans.remove": true}

// personOnly is the list of the verbs only a person's own session, or root, may ever use (G8, #134): restore, sign-in
// and account actions, every change of persons and roles, and the backup key.
func personOnly(verb string) bool {
	for _, prefix := range []string{"restore.", "account.", "auth.", "persons."} {
		if strings.HasPrefix(verb, prefix) && verb != "persons.list" && verb != "persons.get" {
			return true
		}
	}
	return verb == "backup.set_key"
}

// TestTheVerbsOnlyAPersonMayUse: the table marks exactly these verbs "person-only", before #134 enforces it.
func TestTheVerbsOnlyAPersonMayUse(t *testing.T) {
	marked := 0
	for _, row := range table {
		if row.personOnly != personOnly(row.name) {
			t.Errorf("%s: person-only is %v", row.name, row.personOnly)
		}
		if row.personOnly {
			marked++
		}
	}
	if marked != 23 {
		t.Errorf("%d verbs are person-only, want 23", marked)
	}
}

// want is the answer the classes give: root is the empty role.
func want(class string, role Role, verb string, ch Channel) Access {
	if ch == Root {
		if role == "" && (class == "root" || class == "staff-read-root" || rootUsers[verb]) {
			return All
		}
		return None
	}
	if ch != ByPerson || role == "" {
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
	case "readers", "everyone", "self":
		if in(Owner, Operator, Viewer) {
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
	roles := []Role{"", Owner, Operator, Viewer, "admin"}
	channels := []Channel{Root, ByPerson, "web"}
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
				}
			}
		}
	}
}

// The owner's rules, each said once more on its own.
func TestRulesOfTheTable(t *testing.T) {
	// Sign-in and the account are for every person, and each acts on the caller alone, whatever the role.
	self := func(name string) bool {
		return strings.HasPrefix(name, "auth.") || strings.HasPrefix(name, "account.")
	}
	for _, row := range table {
		for role, access := range row.roles {
			if access != All {
				t.Errorf("%s gives %s %v: a role reaches every object or none", row.name, role, access)
			}
			if role == Viewer && row.scope != ScopeRead && !self(row.name) {
				t.Errorf("a viewer only reads, and %s is of the scope %s", row.name, row.scope)
			}
			if role != Owner && strings.HasPrefix(row.name, "persons.") && row.scope != ScopeRead {
				t.Errorf("only an owner changes persons and roles, not %s through %s", role, row.name)
			}
			if role != Owner && role != Operator &&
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
	if _, _, err := policy(Owner, "persons.set_role", ByPerson); err != nil {
		t.Errorf("an owner sets a role through a console: %v", err)
	}
	for _, role := range []Role{Operator, Viewer, ""} {
		for _, ch := range []Channel{ByPerson, Root} {
			if _, _, err := policy(role, "persons.set_role", ch); err == nil {
				t.Errorf("%q sets a role on %s", role, ch)
			}
		}
	}
}

func TestUnknownVerbAndChannel(t *testing.T) {
	if _, _, err := policy(Owner, "users.delete_all", ByPerson); !errors.Is(err, ErrUnknownVerb) {
		t.Errorf("an unknown verb: %v", err)
	}
	if _, _, err := policy(Owner, "whoami", "ssh"); !errors.Is(err, ErrForbidden) {
		t.Errorf("an unknown channel: %v", err)
	}
}
