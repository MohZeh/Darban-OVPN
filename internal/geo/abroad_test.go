package geo

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"testing"
)

// A rule of the fake DNS server for one name.
type dnsRule struct {
	ip       net.IP // the address answered; nil answers NXDOMAIN
	silent   bool   // never answers
	truncate bool   // over UDP: an empty answer with TC set; the full answer comes over TCP
	servfail bool
}

// dnsReply builds the answer to a query.
func dnsReply(query []byte, rule dnsRule, truncated bool) []byte {
	at := 12
	for query[at] != 0 {
		at += int(query[at]) + 1
	}
	question := query[12 : at+5]
	header := make([]byte, 12)
	copy(header, query[:2])
	binary.BigEndian.PutUint16(header[4:], 1)
	flags := uint16(0x8180)
	switch {
	case rule.servfail:
		flags = 0x8182
	case truncated:
		flags |= 0x0200
	case rule.ip == nil:
		flags = 0x8183
	}
	binary.BigEndian.PutUint16(header[2:], flags)
	reply := append(header, question...)
	if rule.ip != nil && !truncated && !rule.servfail {
		binary.BigEndian.PutUint16(reply[6:], 1)
		reply = append(reply, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4)
		reply = append(reply, rule.ip.To4()...)
	}
	return reply
}

func dnsName(query []byte) string {
	var name string
	for at := 12; query[at] != 0; at += int(query[at]) + 1 {
		name += string(query[at+1:at+1+int(query[at])]) + "."
	}
	return name
}

// fakeDNS answers A questions on 127.0.0.1 over UDP and TCP, on one port, by the rules of the names. It returns the port.
func fakeDNS(t *testing.T, rules map[string]dnsRule) string {
	t.Helper()
	var udp net.PacketConn
	var tcp net.Listener
	for try := 0; ; try++ {
		var err error
		if udp, err = net.ListenPacket("udp4", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		if tcp, err = net.Listen("tcp4", udp.LocalAddr().String()); err == nil {
			break
		}
		udp.Close()
		if try == 20 {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { udp.Close(); tcp.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, peer, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			rule := rules[dnsName(buf[:n])]
			if !rule.silent {
				udp.WriteTo(dnsReply(buf[:n], rule, rule.truncate), peer)
			}
		}
	}()
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var size [2]byte
				if _, err := io.ReadFull(conn, size[:]); err != nil {
					return
				}
				query := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(conn, query); err != nil {
					return
				}
				rule := rules[dnsName(query)]
				if rule.silent {
					return
				}
				reply := dnsReply(query, rule, false)
				binary.BigEndian.PutUint16(size[:], uint16(len(reply)))
				conn.Write(append(size[:], reply...))
			}()
		}
	}()
	return fmt.Sprint(udp.LocalAddr().(*net.UDPAddr).Port)
}

func abroadSetup(t *testing.T, names string, rules map[string]dnsRule) (AbroadOptions, string) {
	t.Helper()
	dir := t.TempDir()
	ranges := filepath.Join(dir, "ir.v4")
	write(t, ranges, "37.1.0.0/24\n")
	out := filepath.Join(dir, "names-abroad.txt")
	o := AbroadOptions{Source: serve(t, map[string]string{"ir.txt": names}), File: "ir.txt", Ranges: ranges,
		Server: "127.0.0.1", Port: fakeDNS(t, rules), Threads: 3, Out: out}
	return o, out
}

func TestAbroad(t *testing.T) {
	home, away := net.IPv4(37, 1, 0, 5), net.IPv4(46, 1, 0, 5)
	o, out := abroadSetup(t, "domain:home.ir\ndomain:away.ir\ndomain:gone.ir\nkeyword:x\n", map[string]dnsRule{
		"home.ir.": {ip: home}, "away.ir.": {ip: away}})
	var stdout bytes.Buffer
	if err := Abroad(o, &stdout); err != nil {
		t.Fatal(err)
	}
	if got := read(t, out); got != "away.ir\n" || stdout.String() != "names=1\n" {
		t.Errorf("abroad = %q, printed %q", got, stdout.String())
	}

	// The DNS is not reached: nothing answers, and the last list stays.
	closed, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := fmt.Sprint(closed.LocalAddr().(*net.UDPAddr).Port)
	closed.Close()
	live := o.Port
	o.Port = dead
	stdout.Reset()
	if why := reason(Abroad(o, &stdout)); why != "only 0 of 3 names answered: is 127.0.0.1 reachable?" {
		t.Errorf("reason = %q", why)
	}
	if got := read(t, out); got != "away.ir\n" || stdout.Len() != 0 {
		t.Errorf("the list is %q, printed %q", got, stdout.String())
	}

	// No ranges of the country, no list of names: refused before anything is asked.
	o.Port = live
	good := o.Ranges
	o.Ranges = filepath.Join(filepath.Dir(good), "none.v4")
	if why := reason(Abroad(o, &stdout)); why != "the list of addresses of the country is not here" {
		t.Errorf("reason = %q", why)
	}
	o.Ranges = good
	o.File = "missing.txt"
	if why := reason(Abroad(o, &stdout)); why != "could not download missing.txt: HTTP 404" {
		t.Errorf("reason = %q", why)
	}
}

func TestAbroadTruncatedAnswerIsAskedAgainOverTCP(t *testing.T) {
	o, out := abroadSetup(t, "domain:big.ir\ndomain:home.ir\n", map[string]dnsRule{
		"big.ir.": {ip: net.IPv4(46, 1, 0, 5), truncate: true}, "home.ir.": {ip: net.IPv4(37, 1, 0, 5)}})
	var stdout bytes.Buffer
	if err := Abroad(o, &stdout); err != nil {
		t.Fatal(err)
	}
	if got := read(t, out); got != "big.ir\n" {
		t.Errorf("list = %q", got)
	}
}

func TestAbroadNameThatDoesNotAnswerKeepsYesterdaysPlace(t *testing.T) {
	o, out := abroadSetup(t, "domain:a.ir\ndomain:b.ir\ndomain:slow.ir\ndomain:new.ir\ndomain:bad.ir\ndomain:dropped.ir\n",
		map[string]dnsRule{
			"a.ir.": {ip: net.IPv4(46, 1, 0, 1)}, "b.ir.": {ip: net.IPv4(37, 1, 0, 2)},
			"slow.ir.": {silent: true}, "new.ir.": {silent: true}, "bad.ir.": {servfail: true},
			"dropped.ir.": {}, // NXDOMAIN: a real answer, so it leaves the list
		})
	// Yesterday: b and slow and bad and dropped were abroad; b has now moved inside the country.
	write(t, out, "b.ir\nbad.ir\ndropped.ir\nslow.ir\n")
	var stdout bytes.Buffer
	if err := Abroad(o, &stdout); err != nil {
		t.Fatal(err)
	}
	// a is new and answered; b answered inside; slow and bad did not answer and were there; new did not and was not.
	if got := read(t, out); got != "a.ir\nbad.ir\nslow.ir\n" || stdout.String() != "names=3\n" {
		t.Errorf("list = %q, printed %q", got, stdout.String())
	}
}

func TestAbroadTooFewAnswersRefusesAndKeepsTheFile(t *testing.T) {
	rules := map[string]dnsRule{"a.ir.": {ip: net.IPv4(46, 1, 0, 1)}}
	text := "domain:a.ir\n"
	for i := 0; i < 11; i++ {
		name := fmt.Sprintf("n%d.ir", i)
		text += "domain:" + name + "\n"
		rules[name+"."] = dnsRule{silent: true}
	}
	o, out := abroadSetup(t, text, rules)
	write(t, out, "a.ir\nold.ir\n")
	var stdout bytes.Buffer
	// 1 of 12 answered is under a tenth.
	if why := reason(Abroad(o, &stdout)); why != "only 1 of 12 names answered: is 127.0.0.1 reachable?" {
		t.Errorf("reason = %q", why)
	}
	if got := read(t, out); got != "a.ir\nold.ir\n" || stdout.Len() != 0 {
		t.Errorf("list = %q, printed %q", got, stdout.String())
	}
}

func TestAbroadUnreadableLastListIsNotReplaced(t *testing.T) {
	o, out := abroadSetup(t, "domain:a.ir\n", map[string]dnsRule{"a.ir.": {ip: net.IPv4(46, 1, 0, 1)}})
	o.Out = filepath.Dir(out) // a folder: it exists but cannot be read as a file
	var stdout bytes.Buffer
	if err := Abroad(o, &stdout); err == nil || stdout.Len() != 0 {
		t.Errorf("err = %v, printed %q", err, stdout.String())
	}
}
