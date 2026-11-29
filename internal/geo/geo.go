package geo

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"
)

// A list may shrink from one day to the next, but not to less than half.
const minShareOfLast = 0.5

// The ranges of Iranian CDNs, some of which are outside Iran, go with the list of Iran.
var extraFiles = map[string][]string{
	"ir": {"text/arvancloud.txt", "text/derakcloud.txt", "text/iranserver.txt", "text/parspack.txt"},
}

func isCountry(code string) bool {
	return len(code) == 2 && code[0] >= 'a' && code[0] <= 'z' && code[1] >= 'a' && code[1] <= 'z'
}

func netLines(nets []Net) []string {
	out := make([]string, len(nets))
	for i, n := range nets {
		out[i] = n.String()
	}
	return out
}

func isRefused(err error) bool {
	var r *Refused
	return errors.As(err, &r)
}

func downloadFailed(name string, err error) error {
	if isRefused(err) {
		return err
	}
	return refuse("could not download %s: %s", name, err)
}

// FetchOptions are the options of Fetch.
type FetchOptions struct {
	Source  string // the folder the lists are downloaded from, as a URL ending in /
	Country string // a two-letter code
	Out     string // the list of the country; replaced only when the new one passes every check
}

// Fetch downloads the ranges of one country, with those of the Iranian CDNs for Iran, checks them and writes them
// merged, one range per line. The file is replaced only when the new list passes every check; otherwise it stays as
// it was, byte for byte. It prints ranges=<n> addresses=<n>.
func Fetch(o FetchOptions, stdout, stderr io.Writer) error {
	if !isCountry(o.Country) {
		return refuse("%s is not a two-letter country code", o.Country)
	}
	main := "text/" + o.Country + ".txt"
	text, err := download(o.Source, main)
	if err != nil {
		return downloadFailed(main, err)
	}
	found, err := ParseRanges(text, main)
	if err != nil {
		return err
	}
	for _, name := range extraFiles[o.Country] {
		text, err := download(o.Source, name)
		if err == nil {
			var more []Net
			if more, err = ParseRanges(text, name); err == nil {
				found = append(found, more...)
				continue
			}
		}
		if isRefused(err) {
			return err
		}
		// The CDN lists are small extras; the list of the country stands without them.
		fmt.Fprintf(stderr, "note: %s was not downloaded: %s\n", name, err)
	}
	ranges := collapse(found)
	if len(ranges) == 0 {
		return refuse("the list of %s has no address range", strings.ToUpper(o.Country))
	}
	last, err := ReadRanges(o.Out)
	if err != nil {
		return fmt.Errorf("the last list could not be read, so it was not replaced: %w", err)
	}
	if len(last) > 0 && float64(len(ranges)) < float64(len(last))*minShareOfLast {
		return refuse("the new list has %d ranges, less than half of the %d of the last one", len(ranges), len(last))
	}
	if err := writeLines(o.Out, netLines(ranges), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "ranges=%d addresses=%d\n", len(ranges), totalAddresses(ranges))
	return nil
}

// MergeOptions are the options of Merge.
type MergeOptions struct {
	Out   string
	Lists []string // files written by Fetch
	Extra string   // more ranges, separated by spaces
}

// Merge writes the ranges of the lists and the extra ones, merged, one per line; it removes Out when there are none.
// It prints ranges=<n>.
func Merge(o MergeOptions, stdout io.Writer) error {
	var found []Net
	for _, path := range o.Lists {
		nets, err := ReadRanges(path)
		if err != nil {
			return err
		}
		found = append(found, nets...)
	}
	for _, word := range strings.Fields(o.Extra) {
		n, ok := parseNet(word, false)
		if !ok {
			return fmt.Errorf("%q is not an IPv4 address or range", word)
		}
		if Blockable(n) {
			found = append(found, n)
		}
	}
	ranges := collapse(found)
	if len(ranges) > 0 {
		if err := writeLines(o.Out, netLines(ranges), 0o600); err != nil {
			return err
		}
	} else if err := os.Remove(o.Out); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	fmt.Fprintf(stdout, "ranges=%d\n", len(ranges))
	return nil
}

// routeCost is what OpenVPN 3 counts for one pushed route: 64 bytes for the option, 16 for each word, and the words.
func routeCost(n Net) int {
	cost := 64
	for _, word := range []string{"route", addrString(n.Addr), n.Mask(), "net_gateway"} {
		cost += 16 + len(word)
	}
	return cost
}

// RoutesOptions are the options of Routes.
type RoutesOptions struct {
	Lists   []string
	Out     string
	Android string // "yes" or "no"
	Budget  int
}

// Routes writes the ranges of the lists as OpenVPN options that send them outside the tunnel, one
// push "route <network> <mask> net_gateway" per line, after a first line that says whether Android phones get them.
// The largest ranges come first, while they fit the budget, counted as OpenVPN 3 counts pushed options. The file is
// readable by all: OpenVPN's own user reads it at each connection. It prints, for each list, list=<file> ranges=<n>
// sent=<n> share=<percent of its addresses>, then routes=<n>.
func Routes(o RoutesOptions, stdout io.Writer) error {
	type item struct {
		net  Net
		list int
	}
	lists := make([][]Net, len(o.Lists))
	var every []item
	nonEmpty := false
	for i, path := range o.Lists {
		nets, err := ReadRanges(path)
		if err != nil {
			return err
		}
		lists[i] = nets
		nonEmpty = nonEmpty || len(nets) > 0
		for _, n := range nets {
			every = append(every, item{n, i})
		}
	}
	if !nonEmpty {
		return refuse("the lists are empty")
	}
	// The largest ranges of all the lists first: they carry the most addresses for the same cost.
	sort.SliceStable(every, func(a, b int) bool {
		if every[a].net.Size() != every[b].net.Size() {
			return every[a].net.Size() > every[b].net.Size()
		}
		return every[a].net.Addr < every[b].net.Addr
	})
	var chosen []item
	spent := 0
	seen := map[Net]bool{}
	for _, it := range every {
		// A range two lists share, such as a CDN in two countries, goes once, counted for the first.
		if seen[it.net] || spent+routeCost(it.net) > o.Budget {
			continue
		}
		seen[it.net] = true
		chosen = append(chosen, it)
		spent += routeCost(it.net)
	}
	out := []string{"# darban-direct 1 android=" + o.Android}
	for _, it := range chosen {
		out = append(out, fmt.Sprintf("push \"route %s %s net_gateway\"", addrString(it.net.Addr), it.net.Mask()))
	}
	if err := writeLines(o.Out, out, 0o644); err != nil {
		return err
	}
	for i, path := range o.Lists {
		var sent []Net
		for _, it := range chosen {
			if it.list == i {
				sent = append(sent, it.net)
			}
		}
		share := 0.0
		if total := totalAddresses(lists[i]); total > 0 {
			share = 100.0 * float64(totalAddresses(sent)) / float64(total)
		}
		fmt.Fprintf(stdout, "list=%s ranges=%d sent=%d share=%.1f\n", path, len(lists[i]), len(sent), share)
	}
	fmt.Fprintf(stdout, "routes=%d\n", len(chosen))
	return nil
}

// keepNames writes a list of names, unless it is empty or has shrunk to less than half of the last one. It prints
// names=<n>.
func keepNames(path string, names map[string]bool, stdout io.Writer) error {
	if len(names) == 0 {
		return refuse("the list has no name")
	}
	last, err := ReadNames(path)
	if err != nil {
		return fmt.Errorf("the last list could not be read, so it was not replaced: %w", err)
	}
	if len(last) > 0 && float64(len(names)) < float64(len(last))*minShareOfLast {
		return refuse("the new list has %d names, less than half of the %d of the last one", len(names), len(last))
	}
	if err := writeLines(path, sortedNames(names), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "names=%d\n", len(names))
	return nil
}

// NamesOptions are the options of Names.
type NamesOptions struct {
	Source string
	Files  []string // lists of names in the folder of the source
	Out    string
}

// Names downloads lists of names and writes them merged, sorted, one per line. It prints names=<n>.
func Names(o NamesOptions, stdout io.Writer) error {
	found := map[string]bool{}
	for _, name := range o.Files {
		text, err := download(o.Source, name)
		if err != nil {
			return downloadFailed(name, err)
		}
		more, err := ParseNames(text, name)
		if err != nil {
			return err
		}
		for n := range more {
			found[n] = true
		}
	}
	return keepNames(o.Out, found, stdout)
}

// NameEntry is the name a typed one stands for, such as example.com.
func NameEntry(value string) (string, error) {
	clean, ok := CleanName(value)
	if !ok {
		return "", refuse("not a name, such as example.com")
	}
	return clean, nil
}

// RPZOptions are the options of RPZ.
type RPZOptions struct {
	Lists []string // lists of names written by Names or Abroad
	Block string   // more names, separated by spaces
	Allow string   // names that pass, with all under them, even inside a blocked one
	Out   string
	Now   time.Time // the serial of the zone is its Unix time
}

// RPZ writes a zone of response policy for Unbound: each blocked name and all under it answer NXDOMAIN, and each
// allowed name, with all under it, passes, even inside a blocked one. It prints blocked=<n> allowed=<n>.
func RPZ(o RPZOptions, stdout io.Writer) error {
	block := map[string]bool{}
	for _, path := range o.Lists {
		names, err := ReadNames(path)
		if err != nil {
			return err
		}
		for n := range names {
			block[n] = true
		}
	}
	for _, word := range strings.Fields(o.Block) {
		if clean, ok := CleanName(word); ok {
			block[clean] = true
		}
	}
	allow := map[string]bool{}
	for _, word := range strings.Fields(o.Allow) {
		if clean, ok := CleanName(word); ok {
			allow[clean] = true
		}
	}
	allowed := func(name string) bool {
		for a := range allow {
			if name == a || strings.HasSuffix(name, "."+a) {
				return true
			}
		}
		return false
	}
	for name := range block {
		if allowed(name) {
			delete(block, name)
		}
	}
	out := []string{
		"$ORIGIN darban.rpz.", "$TTL 300",
		fmt.Sprintf("@ IN SOA localhost. root.localhost. %d 3600 600 86400 300", o.Now.Unix()),
		"@ IN NS localhost.",
	}
	for _, name := range sortedNames(allow) {
		out = append(out, name+" CNAME rpz-passthru.", "*."+name+" CNAME rpz-passthru.")
	}
	for _, name := range sortedNames(block) {
		out = append(out, name+" CNAME .", "*."+name+" CNAME .")
	}
	if err := writeLines(o.Out, out, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "blocked=%d allowed=%d\n", len(block), len(allow))
	return nil
}
