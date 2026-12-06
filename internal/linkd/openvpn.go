//go:build linux

package linkd

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/MohZeh/Darban-OVPN/internal/mgmt"
)

// What OpenVPN's port-share writes in each file: the address of the client it hands over, as [AF_INET]a.b.c.d:port.
var sharedRE = regexp.MustCompile(`^\[AF_INET6?\]([0-9A-Fa-f.:]{2,45}):[0-9]{1,5}$`)

func confWords(serverConf string) ([][]string, bool) {
	data, err := os.ReadFile(serverConf)
	if err != nil {
		return nil, false
	}
	var words [][]string
	for _, line := range strings.Split(string(data), "\n") {
		words = append(words, strings.Fields(line))
	}
	return words, true
}

// eventsOn is true when server.conf runs darban's connection event script, by the same rule darban uses: one
// client-connect and one client-disconnect line, each with exactly that script. darban then ends a link at the
// first connection itself, and this service stays away from the management interface. Anything else, such as one
// of the two lines alone or another path, leaves the link service watching that interface as before.
func eventsOn(serverConf, script string) bool {
	words, ok := confWords(serverConf)
	if !ok {
		return false
	}
	for _, directive := range []string{"client-connect", "client-disconnect"} {
		var lines [][]string
		for _, w := range words {
			if len(w) > 0 && w[0] == directive {
				lines = append(lines, w)
			}
		}
		if len(lines) != 1 || len(lines[0]) != 2 || lines[0][1] != script {
			return false
		}
	}
	return true
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// connectedClients maps each connected client name to when its newest session began, or is nil when OpenVPN
// cannot say. It asks through darban's management package, under the lock every other caller takes.
func connectedClients(m *mgmt.Endpoint, timeout time.Duration) map[string]int64 {
	if m == nil {
		return nil
	}
	lines, err := mgmt.Exchange(m, "status 3", timeout)
	if err != nil {
		return nil
	}
	since := map[string]int64{}
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		if len(fields) > 8 && fields[0] == "CLIENT_LIST" && isDigits(fields[8]) {
			began, err := strconv.ParseInt(fields[8], 10, 64)
			if err != nil {
				continue
			}
			if old, seen := since[fields[1]]; !seen || began > old {
				since[fields[1]] = began
			}
		}
	}
	return since
}

// sharedAddress is the real address of a connection OpenVPN's port-share handed over. It hands this service each
// connection to its TCP port that is not OpenVPN, from 127.0.0.1, and writes a file named by the address this
// service sees as its peer, which holds the client's real address. It is read while the connection is open, since
// OpenVPN removes it when the connection closes; it may come a moment after the connection, so it is looked for a
// few times, never past the deadline. Only that file counts, never a header (H8). ok is false when there is no
// file, or it holds no address.
func sharedAddress(dir string, peer netip.AddrPort, tries int, pause time.Duration, until time.Time) (string, bool) {
	path := filepath.Join(dir, fmt.Sprintf("[AF_INET]%s:%d", peer.Addr(), peer.Port()))
	for try := 0; try < tries; try++ {
		if try > 0 {
			if time.Now().Add(pause).After(until) {
				return "", false
			}
			time.Sleep(pause)
		}
		fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if errors.Is(err, syscall.ENOENT) {
			continue
		}
		if err != nil {
			return "", false
		}
		var st syscall.Stat_t
		buf := make([]byte, 128)
		n := 0
		err = syscall.Fstat(fd, &st)
		if err == nil && st.Mode&syscall.S_IFMT != syscall.S_IFREG {
			err = syscall.EINVAL
		}
		if err == nil {
			n, err = syscall.Read(fd, buf)
		}
		syscall.Close(fd)
		if err != nil || n < 0 {
			return "", false
		}
		match := sharedRE.FindStringSubmatch(strings.TrimSpace(string(buf[:n])))
		if match == nil {
			// Not written whole yet: OpenVPN writes it right after the connection.
			continue
		}
		addr, err := netip.ParseAddr(match[1])
		if err != nil || addr.Zone() != "" {
			return "", false
		}
		return addr.String(), true
	}
	return "", false
}
