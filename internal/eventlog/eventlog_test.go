package eventlog

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEventsHaveTheirNumberNodeAndEngine(t *testing.T) {
	l := &Log{Dir: t.TempDir(), Now: func() time.Time { return time.Unix(1796083200, 0) }}
	for _, k := range []string{Connected, Disconnected, SettingsRolledBack} {
		if _, err := l.Append(k, "", "k7m2p9xq4tw8n3ra", ""); err != nil {
			t.Fatal(err)
		}
	}
	got, next, err := l.Since(0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || next != 3 {
		t.Fatalf("got %d events, next %d", len(got), next)
	}
	for i, e := range got {
		if e.Seq != uint64(i+1) || e.Node != "local" || e.Engine != "openvpn" || e.Time != 1796083200 {
			t.Errorf("event %d: %+v", i, e)
		}
	}
	got, next, _ = l.Since(1, 1, nil)
	if len(got) != 1 || got[0].Seq != 2 || next != 2 {
		t.Errorf("a page of one after 1: %+v, next %d", got, next)
	}
	got, next, _ = l.Since(3, 0, nil)
	if len(got) != 0 || next != 3 {
		t.Errorf("nothing newer: %+v, next %d", got, next)
	}
}

func TestAKindOrValueItDoesNotKnowIsRefused(t *testing.T) {
	l := &Log{Dir: t.TempDir()}
	if _, err := l.Append("exploded", "", "", ""); err == nil {
		t.Error("an unknown kind was written")
	}
	if _, err := l.Append(Connected, "", "a b\nc", ""); err == nil {
		t.Error("a line break was written")
	}
}

func TestATornLineIsCutAndTheNumbersGoOn(t *testing.T) {
	dir := t.TempDir()
	l := &Log{Dir: dir}
	if _, err := l.Append(Connected, "", "p1", ""); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, File), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"seq":2,"ti`)
	f.Close()
	if got, _, err := l.Since(0, 0, nil); err != nil || len(got) != 1 {
		t.Fatalf("a torn last line is left out: %v %v", got, err)
	}
	e, err := l.Append(Disconnected, "", "p1", "")
	if err != nil || e.Seq != 2 {
		t.Fatalf("%+v %v", e, err)
	}
	if got, _, err := l.Since(0, 0, nil); err != nil || len(got) != 2 {
		t.Fatalf("after the next event: %v %v", got, err)
	}
}

func TestTheNumbersGoOnAfterTheLogTurns(t *testing.T) {
	dir := t.TempDir()
	l := &Log{Dir: dir}
	l.Append(Connected, "", "p1", "")
	if err := os.Rename(filepath.Join(dir, File), filepath.Join(dir, Old)); err != nil {
		t.Fatal(err)
	}
	e, err := l.Append(Connected, "", "p1", "")
	if err != nil || e.Seq != 2 {
		t.Fatalf("%+v %v", e, err)
	}
	got, _, _ := l.Since(0, 0, nil)
	if len(got) != 2 || got[0].Seq != 1 {
		t.Errorf("%+v", got)
	}
}
