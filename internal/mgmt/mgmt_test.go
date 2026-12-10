//go:build linux

package mgmt

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fake is a management interface like OpenVPN's: one connection at a time, a banner first, one command, a reply.
type fake struct {
	dir, conf string
	handle    func(conn net.Conn, command string)
	open      atomic.Int32 // connections being served now
	most      atomic.Int32 // the most there ever were at once
	commands  chan string
}

func TestMain(m *testing.M) {
	dir, _ := os.MkdirTemp("", "ml")
	os.Setenv("DARBAN_MGMT_LOCK", filepath.Join(dir, "lock"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func newFake(t *testing.T, handle func(conn net.Conn, command string)) *fake {
	t.Helper()
	dir, err := os.MkdirTemp("", "m")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &fake{dir: dir, conf: filepath.Join(dir, "server.conf"), handle: handle, commands: make(chan string, 64)}
	listener, err := net.Listen("unix", filepath.Join(dir, "m.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	os.WriteFile(f.conf, []byte("port 1194\nmanagement m.sock unix\n"), 0o600)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			// OpenVPN serves one connection at a time: the next one waits in the queue.
			func() {
				defer conn.Close()
				now := f.open.Add(1)
				defer f.open.Add(-1)
				for {
					most := f.most.Load()
					if now <= most || f.most.CompareAndSwap(most, now) {
						break
					}
				}
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				fmt.Fprint(conn, ">INFO:OpenVPN Management Interface Version 5 -- type 'help' for more info\r\n")
				line, err := bufio.NewReader(conn).ReadString('\n')
				if err != nil {
					return
				}
				command := strings.TrimSpace(line)
				f.commands <- command
				if command != "quit" {
					f.handle(conn, command)
				}
			}()
		}
	}()
	return f
}

func status(conn net.Conn, command string) {
	switch {
	case command == "status 3":
		fmt.Fprint(conn, "TITLE\tOpenVPN\r\nCLIENT_LIST\talice\t198.51.100.7:1\r\n>LOG:noise\r\nEND\r\n")
	case strings.HasPrefix(command, "kill "):
		name := strings.TrimPrefix(command, "kill ")
		if name == "alice" {
			fmt.Fprintf(conn, "SUCCESS: common name '%s' found, 1 client(s) killed\r\n", name)
		} else {
			fmt.Fprintf(conn, "ERROR: common name '%s' not found\r\n", name)
		}
	}
}

func TestStatusReadsToEND(t *testing.T) {
	f := newFake(t, status)
	reply, err := Exchange(FromConf(f.conf), "status 3", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"TITLE\tOpenVPN", "CLIENT_LIST\talice\t198.51.100.7:1", "END"}
	if strings.Join(reply, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", reply)
	}
}

func TestSlowInterfaceEndsAtTheDeadline(t *testing.T) {
	// It answers, but never finishes the reply.
	f := newFake(t, func(conn net.Conn, command string) {
		fmt.Fprint(conn, "TITLE\tOpenVPN\r\n")
		time.Sleep(3 * time.Second)
	})
	began := time.Now()
	_, err := Exchange(FromConf(f.conf), "status 3", 600*time.Millisecond)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("got %v", err)
	}
	if took := time.Since(began); took > 1500*time.Millisecond {
		t.Fatalf("it went on past the deadline: %v", took)
	}
}

func TestSilentInterfaceEndsAtTheDeadline(t *testing.T) {
	f := newFake(t, func(conn net.Conn, command string) { time.Sleep(3 * time.Second) })
	began := time.Now()
	_, err := Exchange(FromConf(f.conf), "status 3", 600*time.Millisecond)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("got %v", err)
	}
	// The command went out, so OpenVPN may have done it; without an interface to send it to, nothing was done.
	if !Sent(err) {
		t.Errorf("%v does not say that the command was sent", err)
	}
	if _, err := Exchange(nil, "status 3", time.Second); !errors.Is(err, ErrNoInterface) || Sent(err) {
		t.Errorf("without an interface: %v", err)
	}
	if took := time.Since(began); took > 1500*time.Millisecond {
		t.Fatalf("it went on past the deadline: %v", took)
	}
}

func TestKillAnswers(t *testing.T) {
	f := newFake(t, status)
	var out, errOut bytes.Buffer
	for _, c := range []struct {
		name string
		want int
	}{{"alice", 0}, {"nobody", exitNoSess}} {
		out.Reset()
		if got := Run([]string{"kill", "--conf", f.conf, "--name", c.name}, &out, &errOut); got != c.want {
			t.Errorf("kill %s: exit %d, %s", c.name, got, errOut.String())
		}
	}
	if got := Run([]string{"kill", "--conf", f.conf, "--name", "a\nb"}, &out, &errOut); got != exitUsage {
		t.Errorf("a name with a line break: exit %d", got)
	}
}

func TestTwoCallersNeverMixReplies(t *testing.T) {
	f := newFake(t, func(conn net.Conn, command string) {
		time.Sleep(50 * time.Millisecond)
		status(conn, command)
	})
	endpoint := FromConf(f.conf)
	var wg sync.WaitGroup
	results := make([][]string, 6)
	errs := make([]error, 6)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			command := "status 3"
			if i%2 == 1 {
				command = "kill alice"
			}
			results[i], errs[i] = Exchange(endpoint, command, 5*time.Second)
		}(i)
	}
	wg.Wait()
	for i, reply := range results {
		if errs[i] != nil {
			if !errors.Is(errs[i], ErrBusy) {
				t.Errorf("caller %d: %v", i, errs[i])
			}
			continue
		}
		text := strings.Join(reply, "|")
		if i%2 == 0 && !strings.HasSuffix(text, "|END") || i%2 == 1 && !strings.HasPrefix(text, "SUCCESS:") {
			t.Errorf("caller %d got another's reply: %q", i, text)
		}
	}
	if most := f.most.Load(); most > 1 {
		t.Errorf("the interface had %d connections at once", most)
	}
}

func TestBusyWhenTheLockStaysHeld(t *testing.T) {
	f := newFake(t, status)
	endpoint := FromConf(f.conf)
	unlock, err := lock(endpoint.Lock, time.Now().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	began := time.Now()
	_, err = Exchange(endpoint, "status 3", 600*time.Millisecond)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("got %v", err)
	}
	if took := time.Since(began); took > time.Second {
		t.Fatalf("busy took %v", took)
	}
	var out, errOut bytes.Buffer
	if got := Run([]string{"status", "--conf", f.conf, "--timeout", "0.6"}, &out, &errOut); got != exitBusy || !strings.Contains(errOut.String(), "busy") {
		t.Errorf("exit %d: %s", got, errOut.String())
	}
}

func TestLockIsNotBesideServerConf(t *testing.T) {
	// Units that run with /etc read-only still take the lock: it is under /run, whatever server.conf says.
	os.Unsetenv("DARBAN_MGMT_LOCK")
	defer os.Setenv("DARBAN_MGMT_LOCK", filepath.Join(t.TempDir(), "lock"))
	dir := t.TempDir()
	conf := filepath.Join(dir, "server.conf")
	for _, line := range []string{"management m.sock unix", "management 127.0.0.1 7505"} {
		os.WriteFile(conf, []byte(line+"\n"), 0o600)
		e := FromConf(conf)
		if e == nil || e.Lock != "/run/darban-mgmt.lock" || strings.HasPrefix(e.Lock, dir) {
			t.Errorf("%s: lock %+v", line, e)
		}
	}
}

func TestOnlyLocalAddresses(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "server.conf")
	for _, c := range []struct{ line, network, address string }{
		{"management mgmt.sock unix", "unix", filepath.Join(dir, "mgmt.sock")},
		{"management /run/m.sock unix", "unix", "/run/m.sock"},
		{"management 127.0.0.1 7505", "tcp", "127.0.0.1:7505"},
		{"management localhost 7505", "tcp", "localhost:7505"},
		{"management ::1 7505", "tcp", "[::1]:7505"},
		{"management 0.0.0.0 7505", "", ""},
		{"management 192.0.2.5 7505", "", ""},
		{"management 127.0.0.1 7505 pw", "", ""},
		{"management 127.0.0.1 port", "", ""},
		{"management 127.0.0.1 7505\nmanagement m.sock unix", "", ""},
		{"", "", ""},
	} {
		os.WriteFile(conf, []byte(c.line+"\n"), 0o600)
		e := FromConf(conf)
		if (e == nil) != (c.network == "") || (e != nil && (e.Network != c.network || e.Address != c.address)) {
			t.Errorf("%q: got %+v", c.line, e)
		}
	}
	var out, errOut bytes.Buffer
	os.WriteFile(conf, []byte("management 192.0.2.5 7505\n"), 0o600)
	if got := Run([]string{"available", "--conf", conf}, &out, &errOut); got != exitNone {
		t.Errorf("a remote address is available: exit %d", got)
	}
	if _, err := Exchange(FromConf(conf), "status 3", time.Second); !errors.Is(err, ErrNoInterface) {
		t.Errorf("a remote address was used: %v", err)
	}
	os.WriteFile(conf, []byte("management m.sock unix\n"), 0o600)
	if got := Run([]string{"available", "--conf", conf}, &out, &errOut); got != 0 {
		t.Errorf("a unix socket line is not available: exit %d", got)
	}
}

func TestNamesSkipsHalfOpenConnections(t *testing.T) {
	got := Names([]string{"TITLE\tOpenVPN", "HEADER\tCLIENT_LIST\tCommon Name", "CLIENT_LIST\talice\ta", "CLIENT_LIST\tUNDEF\tb", "CLIENT_LIST\t\tc", "END"})
	if len(got) != 1 || !got["alice"] {
		t.Fatalf("got %v", got)
	}
}
