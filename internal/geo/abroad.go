package geo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sort"
	"sync"
	"time"
)

const queryTimeout = 2 * time.Second

// lookup asks the DNS server for the IPv4 addresses of a name with the standard resolver, which retries a truncated
// answer over TCP. answered is true when the server really answered: with addresses, or with the fact that the name
// has none (not found). It is false for a timeout, a failing server or any other error, which say nothing of the name.
func lookup(name, server, port, family string) (found []netip.Addr, answered bool) {
	dialer := net.Dialer{}
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, net.JoinHostPort(server, port))
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	// The trailing dot makes the name absolute, so no search domain of this machine is added to it.
	found, err := resolver.LookupNetIP(ctx, family, name+".")
	if err == nil {
		return found, true
	}
	var failure *net.DNSError
	if errors.As(err, &failure) && failure.IsNotFound {
		return nil, true
	}
	return nil, false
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
	inside := func(ip netip.Addr) bool {
		v4 := ip.As4()
		address := uint32(v4[0])<<24 | uint32(v4[1])<<16 | uint32(v4[2])<<8 | uint32(v4[3])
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
	// A name that does not answer today keeps its place from the last list, so an unstable DNS cannot empty it. A last
	// list that exists but cannot be read stops everything: nothing is written on top of it.
	last, err := ReadNames(o.Out)
	if err != nil {
		return fmt.Errorf("the last list could not be read, so it was not replaced: %w", err)
	}
	results := make([][]netip.Addr, len(names))
	ok := make([]bool, len(names))
	var wait sync.WaitGroup
	work := make(chan int)
	for i := 0; i < max(o.Threads, 1); i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for k := range work {
				results[k], ok[k] = lookup(names[k], o.Server, o.Port, "ip4")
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
		if !ok[k] {
			if last[name] {
				away[name] = true
			}
			continue
		}
		answered++
		if len(results[k]) == 0 {
			continue
		}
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
