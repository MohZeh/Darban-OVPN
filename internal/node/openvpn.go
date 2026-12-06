package node

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/mgmt"
)

// OpenVPN is the engine of this server. It speaks to OpenVPN only through internal/mgmt: one connection at a time,
// under the one lock the menu, the five-minute check and the link service share.
type OpenVPN struct {
	Conf    string
	Timeout time.Duration
}

// Name is v1.EngineOpenVPN.
func (o *OpenVPN) Name() string { return v1.EngineOpenVPN }

func (o *OpenVPN) timeout() time.Duration {
	if o.Timeout > 0 {
		return o.Timeout
	}
	return 10 * time.Second
}

// Transport is the transport of server.conf's proto line.
func (o *OpenVPN) Transport() string { return confTransport(o.Conf) }

// Conns asks "status 3".
func (o *OpenVPN) Conns() ([]Conn, error) {
	reply, err := mgmt.Exchange(mgmt.FromConf(o.Conf), "status 3", o.timeout())
	if err != nil {
		return nil, err
	}
	return ParseStatus(reply, confTransport(o.Conf)), nil
}

// End asks "client-kill ID": the session ends, and its client may connect again.
func (o *OpenVPN) End(id string) error {
	if !digits.MatchString(id) {
		return fmt.Errorf("%w: %q", ErrNoConn, id)
	}
	reply, err := mgmt.Exchange(mgmt.FromConf(o.Conf), "client-kill "+id, o.timeout())
	if err != nil {
		return err
	}
	for _, line := range reply {
		switch {
		case strings.HasPrefix(line, "SUCCESS:"):
			return nil
		case strings.HasPrefix(line, "ERROR:"):
			return fmt.Errorf("%w: %s", ErrNoConn, id)
		}
	}
	return errors.New("the management interface did not confirm the end of the session")
}

var (
	digits = regexp.MustCompile(`^[0-9]{1,10}$`)
	// OpenVPN 2.7 writes the real address with the socket's protocol first: udp4:198.51.100.7:51234 or
	// tcp4-server:198.51.100.7:51234 (lib/darban/sessions.sh, connected_rows).
	protoPrefix = regexp.MustCompile(`^(udp[46]?|tcp[46]?(-server|-client)?):`)
	portSuffix  = regexp.MustCompile(`:[0-9]+$`)
)

// The columns of a CLIENT_LIST row, by the names of its HEADER row; a reply without one has OpenVPN 2.4's order.
var defaultColumns = map[string]int{"Common Name": 1, "Real Address": 2, "Virtual Address": 3, "Bytes Received": 5,
	"Bytes Sent": 6, "Connected Since (time_t)": 8, "Client ID": 10}

// ParseStatus reads the connections of a reply to "status 3". A half-open connection, whose name is UNDEF, and a row
// without a client ID are not one. transport is the server's own, for an address that does not say.
func ParseStatus(reply []string, transport string) []Conn {
	cols := defaultColumns
	for _, line := range reply {
		f := strings.Split(line, "\t")
		if len(f) > 2 && f[0] == "HEADER" && f[1] == "CLIENT_LIST" {
			cols = map[string]int{}
			for i, name := range f[1:] {
				cols[name] = i
			}
		}
	}
	at := func(f []string, name string) string {
		if i, ok := cols[name]; ok && i < len(f) {
			return f[i]
		}
		return ""
	}
	number := func(s string) uint64 {
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return 0
		}
		return n
	}
	out := []Conn{}
	for _, line := range reply {
		f := strings.Split(line, "\t")
		if f[0] != "CLIENT_LIST" {
			continue
		}
		name, id := at(f, "Common Name"), at(f, "Client ID")
		if name == "" || name == "UNDEF" || !digits.MatchString(id) {
			continue
		}
		c := Conn{ID: id, Name: name, Transport: transport, VPNAddress: at(f, "Virtual Address"),
			BytesIn: number(at(f, "Bytes Received")), BytesOut: number(at(f, "Bytes Sent")),
			Since: int64(number(at(f, "Connected Since (time_t)")))}
		address := at(f, "Real Address")
		if m := protoPrefix.FindString(address); m != "" {
			c.Transport = m[:3]
			address = address[len(m):]
		}
		address = portSuffix.ReplaceAllString(address, "")
		c.Address = strings.TrimSuffix(strings.TrimPrefix(address, "["), "]")
		out = append(out, c)
	}
	return out
}

// confTransport is the transport of server.conf's one proto line: tcp for any TCP form, else udp, OpenVPN's default.
func confTransport(serverConf string) string {
	data, err := os.ReadFile(serverConf)
	if err != nil {
		return v1.TransportUDP
	}
	for _, line := range strings.Split(string(data), "\n") {
		if w := strings.Fields(line); len(w) > 1 && w[0] == "proto" && strings.HasPrefix(w[1], "tcp") {
			return v1.TransportTCP
		}
	}
	return v1.TransportUDP
}

// TCPInterface reports whether server.conf's management interface is a TCP port on localhost rather than a unix
// socket: every local process can then send OpenVPN commands. Diagnostics warns about it (lib/darban/health.sh).
func TCPInterface(serverConf string) bool {
	e := mgmt.FromConf(serverConf)
	return e != nil && e.Network == "tcp"
}
