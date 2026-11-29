package geo

import (
	"encoding/binary"
	"io"
	"math/rand/v2"
	"net"
	"sort"
	"sync"
	"time"
)

const queryTimeout = 2 * time.Second

// lookup asks a DNS server over UDP for the IPv4 addresses of a name. It reports false when the name does not exist
// or the server did not answer well, and true with the addresses, which may be none, otherwise.
func lookup(name, server, port string) ([]uint32, bool) {
	ident := uint16(rand.UintN(65536))
	packet := make([]byte, 12, 12+len(name)+6)
	binary.BigEndian.PutUint16(packet[0:], ident)
	binary.BigEndian.PutUint16(packet[2:], 0x0100)
	binary.BigEndian.PutUint16(packet[4:], 1)
	start := 0
	for i := 0; i <= len(name); i++ {
		if i == len(name) || name[i] == '.' {
			packet = append(packet, byte(i-start))
			packet = append(packet, name[start:i]...)
			start = i + 1
		}
	}
	packet = append(packet, 0, 0, 1, 0, 1)
	conn, err := net.Dial("udp4", net.JoinHostPort(server, port))
	if err != nil {
		return nil, false
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(queryTimeout))
	if _, err := conn.Write(packet); err != nil {
		return nil, false
	}
	data := make([]byte, 4096)
	n, err := conn.Read(data)
	if err != nil {
		return nil, false
	}
	return answers(data[:n], ident)
}

// answers reads the IPv4 addresses of a DNS response to a question of this identifier.
func answers(data []byte, ident uint16) ([]uint32, bool) {
	if len(data) < 12 || binary.BigEndian.Uint16(data[0:]) != ident {
		return nil, false
	}
	flags := binary.BigEndian.Uint16(data[2:])
	questions := int(binary.BigEndian.Uint16(data[4:]))
	count := int(binary.BigEndian.Uint16(data[6:]))
	if flags&0x8000 == 0 || flags&0xF != 0 {
		return nil, false
	}
	skipName := func(at int) int {
		for at < len(data) {
			length := int(data[at])
			if length == 0 {
				return at + 1
			}
			if length&0xC0 == 0xC0 {
				return at + 2
			}
			at += length + 1
		}
		return len(data)
	}
	at := 12
	for i := 0; i < questions; i++ {
		at = skipName(at) + 4
	}
	found := []uint32{}
	for i := 0; i < count; i++ {
		at = skipName(at)
		if at+10 > len(data) {
			break
		}
		kind := binary.BigEndian.Uint16(data[at:])
		size := int(binary.BigEndian.Uint16(data[at+8:]))
		at += 10
		if kind == 1 && size == 4 && at+4 <= len(data) {
			found = append(found, binary.BigEndian.Uint32(data[at:]))
		}
		at += size
	}
	return found, true
}

// AbroadOptions are the options of Abroad.
type AbroadOptions struct {
	Source  string // the folder the list of names is downloaded from
	File    string // the list of names of the country
	Ranges  string // the list of ranges of the country, written by Fetch
	Server  string // the DNS server to ask
	Port    string
	Threads int
	Out     string
}

// Abroad writes the names of a country's list whose every address is outside the country's ranges: sites of the
// country that a route around the VPN, or a block by address, cannot reach. It asks Server for each name. It prints
// names=<n>.
func Abroad(o AbroadOptions, stdout io.Writer) error {
	ranges, err := ReadRanges(o.Ranges)
	if err != nil {
		return err
	}
	if len(ranges) == 0 {
		return refuse("the list of addresses of the country is not here")
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].Addr < ranges[j].Addr })
	inside := func(address uint32) bool {
		at := sort.Search(len(ranges), func(i int) bool { return ranges[i].Addr > address }) - 1
		return at >= 0 && address <= ranges[at].last()
	}
	text, err := download(o.Source, o.File)
	if err != nil {
		return downloadFailed(o.File, err)
	}
	set, err := ParseNames(text, o.File)
	if err != nil {
		return err
	}
	names := sortedNames(set)
	results := make([][]uint32, len(names))
	ok := make([]bool, len(names))
	var wait sync.WaitGroup
	work := make(chan int)
	for i := 0; i < max(o.Threads, 1); i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for k := range work {
				results[k], ok[k] = lookup(names[k], o.Server, o.Port)
			}
		}()
	}
	for k := range names {
		work <- k
	}
	close(work)
	wait.Wait()
	answered := 0
	away := map[string]bool{}
	for k, name := range names {
		if !ok[k] || len(results[k]) == 0 {
			continue
		}
		answered++
		outside := true
		for _, address := range results[k] {
			if inside(address) {
				outside = false
				break
			}
		}
		if outside {
			away[name] = true
		}
	}
	// Too few answers means the DNS was not reached, not that the country moved.
	if float64(answered) < float64(len(names))*0.1 {
		return refuse("only %d of %d names answered: is %s reachable?", answered, len(names), o.Server)
	}
	return keepNames(o.Out, away, stdout)
}
