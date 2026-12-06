package users

import (
	"path/filepath"
	"strings"
	"testing"
)

// The additions G7 gives the command line: a user made with explicit limits, and days or bytes added to the limits a
// user has, on the value read under the lock.
func TestExplicitLimitsAndAdditions(t *testing.T) {
	f, _ := upgraded(t)
	if rc, _, errText := call(f, "migrate", "--pki", f.pki, "--ledger", f.ledger, "--server-serial", "1000"); rc != 0 {
		t.Fatalf("migrate: %d %q", rc, errText)
	}
	id := cn(t)
	writeFile(t, filepath.Join(f.ledger, id), "ca_id="+caID+"\nname=Ali\n")
	rc, out, errText := call(f, "create", "--name", "Ali", "--profile", id, "--ledger", f.ledger,
		"--bytes", "1000", "--days", "30", "--reset", "30d", "--start", "created")
	user, ok := strings.CutPrefix(strings.TrimSuffix(out, "\n"), "user\t")
	if rc != 0 || !ok || !ValidID(user) {
		t.Fatalf("create with values: %d %q %q", rc, out, errText)
	}
	_, got, _ := call(f, "get", "--id", user)
	if !strings.Contains(got, "\t1000\t30d\t30\tat\t") {
		t.Errorf("the limits given by value are not on the user: %q", got)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"add-days", "--id", user, "--days", "5"}, "user\t" + user + "\t2\nlimit\tduration\t35\n"},
		{[]string{"add-days", "--id", user, "--days", "7"}, "user\t" + user + "\t3\nlimit\tduration\t42\n"},
		{[]string{"add-volume", "--id", user, "--bytes", "500"}, "user\t" + user + "\t4\nlimit\tvolume\t1500\n"},
	} {
		if rc, out, errText := call(f, c.args...); rc != 0 || out != c.want {
			t.Errorf("%v: %d %q %q", c.args, rc, out, errText)
		}
	}
	// A user with no limit has none to add to: nothing is written.
	id2 := cn(t)
	writeFile(t, filepath.Join(f.ledger, id2), "ca_id="+caID+"\nname=Bo\n")
	_, out, _ = call(f, "create", "--name", "Bo", "--profile", id2, "--ledger", f.ledger)
	free := strings.TrimPrefix(strings.TrimSuffix(out, "\n"), "user\t")
	for _, c := range [][]string{
		{"add-days", "--id", free, "--days", "5"},
		{"add-volume", "--id", free, "--bytes", "5"},
		{"add-days", "--id", user, "--days", "0"},
		{"add-days", "--id", user, "--days", "36500"},
		{"add-volume", "--id", user, "--bytes", "0"},
		{"add-volume", "--id", user, "--bytes", "1152921504606846976"},
		{"add-volume", "--id", user, "--bytes", "many"},
		{"add-days", "--id", "ffffffffffffffffffffffffffffffff", "--days", "1"},
		{"create", "--name", "Cy", "--bytes", "-1"},
		{"create", "--name", "Cy", "--reset", "weekly"},
		{"create", "--name", "Cy", "--start", "soon"},
	} {
		rc, out, errText := call(f, c...)
		if rc != 4 || out != "" || !strings.Contains(errText, "REFUSED: ") {
			t.Errorf("%v: %d %q %q", c, rc, out, errText)
		}
	}
	if _, got, _ := call(f, "get", "--id", user); !strings.Contains(got, "\t1500\t30d\t42\tat\t") {
		t.Errorf("a refused addition changed the user: %q", got)
	}
	if _, got, _ := call(f, "get", "--id", free); !strings.Contains(got, "\t0\tnever\t0\tfirst\t") {
		t.Errorf("a user with no limit changed: %q", got)
	}
	// The sum never passes the largest limit.
	for _, c := range [][]string{
		{"set-duration", "--id", free, "--days", "36000"},
		{"add-days", "--id", free, "--days", "501"},
	} {
		rc, _, _ := call(f, c...)
		if c[0] == "set-duration" && rc != 0 || c[0] == "add-days" && rc != 4 {
			t.Errorf("%v: %d", c, rc)
		}
	}
}

// create-check is create without the write: the store, the name, the plan and the limits are checked under the lock, so
// a caller that issues a certificate first is stopped before it.
func TestCreateCheckAndAPlanWithLimitsOfItsOwn(t *testing.T) {
	f, _ := upgraded(t)
	if rc, out, errText := call(f, "create-check", "--name", "Ali"); rc != 4 || out != "" || !strings.Contains(errText, "REFUSED: no_store") {
		t.Errorf("before the store is made: %d %q %q", rc, out, errText)
	}
	if rc, _, errText := call(f, "migrate", "--pki", f.pki, "--ledger", f.ledger, "--server-serial", "1000"); rc != 0 {
		t.Fatalf("migrate: %d %q", rc, errText)
	}
	if rc, out, errText := call(f, "create-check", "--name", "Ali", "--bytes", "5", "--days", "3", "--reset", "30d", "--start", "created"); rc != 0 || out != "" {
		t.Errorf("a good check: %d %q %q", rc, out, errText)
	}
	_, out, _ := call(f, "plan-create", "--name", "Monthly", "--kind", "base", "--bytes", "500", "--days", "30")
	plan := strings.Split(out, "\t")[1]
	_, out, _ = call(f, "plan-create", "--name", "More", "--kind", "addon", "--bytes", "5")
	addon := strings.Split(out, "\t")[1]
	for _, c := range [][]string{
		{"create-check", "--name", "x\nup /bin/sh"},
		{"create-check", "--name", "x\r\nscript-security 2"},
		{"create-check", "--name", "Ali", "--plan", "ffffffffffffffffffffffffffffffff"},
		{"create-check", "--name", "Ali", "--plan", addon},
		{"create-check", "--name", "Ali", "--days", "36501"},
		{"create-check", "--name", "Ali", "--reset", "weekly"},
		{"create-check", "--name", "Ali", "--start", "soon"},
	} {
		if rc, out, errText := call(f, c...); rc != 4 || out != "" || !strings.Contains(errText, "REFUSED: ") {
			t.Errorf("%q: %d %q %q", c, rc, out, errText)
		}
	}
	id := cn(t)
	writeFile(t, filepath.Join(f.ledger, id), "ca_id="+caID+"\nname=Dee\n")
	rc, out, errText := call(f, "create", "--name", "Dee", "--profile", id, "--ledger", f.ledger, "--plan", plan, "--days", "7")
	user := strings.TrimPrefix(strings.TrimSuffix(out, "\n"), "user\t")
	if rc != 0 || !ValidID(user) {
		t.Fatalf("create from a plan: %d %q %q", rc, out, errText)
	}
	if _, got, _ := call(f, "get", "--id", user); !strings.Contains(got, "\t"+plan+"\t500\tnever\t7\tfirst\t") {
		t.Errorf("the plan's volume, and the days given by value: %q", got)
	}
}
