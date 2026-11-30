package ledger

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// Share is the record of a file kept on the server, <name>.share beside <name>.ovpn (lib/darban/shares.sh): the
// share's own identity, when it was made by both clocks, when it expires, the certificate it holds, where it points,
// and which file it describes. A key this version does not know is kept as it is.
type Share struct {
	ID       string // share_id: 16 hex digits
	Name     string // name: the client
	Serial   string // serial: the certificate, normalized; "" when it was not known
	Created  string // created: seconds since 1970
	Expires  string // expires
	Remote   string // remote: where the profile points, "remote HOST PORT PROTO" joined by ";"
	File     string // file: inode:mtime:size of the profile it describes
	Protocol string // protocol: udp or tcp for a profile shared for one protocol only, else ""
	Boot     string // created_boot: the boot it was made in
	CS       string // created_cs: hundredths of a second since that boot
	US       string // created_us: microseconds since 1970
	Home     string // home: a copy recorded by a version before v1.0 (read only)
	HomeFile string // home_file
	other    []field
}

var (
	shareIDText  = regexp.MustCompile(`^[0-9a-f]{16}$`)
	secondsText  = regexp.MustCompile(`^[0-9]{1,12}$`)
	serialText   = regexp.MustCompile(`^[0-9A-F]+$`)
	protocolText = regexp.MustCompile(`^(udp|tcp)$`)
	fileIDText   = regexp.MustCompile(`^[0-9]+:[0-9]+:[0-9]+$`)
	bootText     = regexp.MustCompile(`^[0-9a-f-]{36}$`)
	anyText      = regexp.MustCompile(`^[^\t]*$`)
)

// shareKeys are the keys of a share record, in the order share_record_write wrote them. required: a record without
// it is damaged. An empty value of the others is no value.
var shareKeys = []struct {
	key      string
	form     *regexp.Regexp
	required bool
	of       func(*Share) *string
}{
	{"share_id", shareIDText, true, func(s *Share) *string { return &s.ID }},
	{"name", ID, false, func(s *Share) *string { return &s.Name }},
	{"serial", serialText, false, func(s *Share) *string { return &s.Serial }},
	{"created", secondsText, true, func(s *Share) *string { return &s.Created }},
	{"expires", secondsText, true, func(s *Share) *string { return &s.Expires }},
	{"remote", anyText, false, func(s *Share) *string { return &s.Remote }},
	{"file", fileIDText, false, func(s *Share) *string { return &s.File }},
	{"protocol", protocolText, false, func(s *Share) *string { return &s.Protocol }},
	{"created_boot", bootText, false, func(s *Share) *string { return &s.Boot }},
	{"created_cs", secondsText, false, func(s *Share) *string { return &s.CS }},
	{"created_us", microText, false, func(s *Share) *string { return &s.US }},
	{"home", anyText, false, func(s *Share) *string { return &s.Home }},
	{"home_file", fileIDText, false, func(s *Share) *string { return &s.HomeFile }},
}

// SharePaths are the profile and its record, for a profile path ending in .ovpn.
func SharePaths(profile string) (string, string, error) {
	base := filepath.Base(profile)
	if !strings.HasSuffix(base, ".ovpn") || !ValidID(strings.TrimSuffix(base, ".ovpn")) {
		return "", "", fmt.Errorf("not a profile of a client: %q", profile)
	}
	return profile, strings.TrimSuffix(profile, ".ovpn") + ".share", nil
}

// ShareState says what ReadShare found.
type ShareState int

const (
	// ShareNone: no record, or a record of another file than the profile there now. A new one may be written.
	ShareNone ShareState = iota
	// ShareOK: a record that describes the profile there now.
	ShareOK
)

// FileID is inode:mtime:size of a regular file that is not a link, as file_id of lib/darban/shares.sh prints it;
// "" when there is none.
func FileID(path string) string {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d", st.Ino, info.ModTime().Unix(), info.Size())
}

// ReadShare reads the record of a kept profile. The record counts only when it describes that very file, the one
// there now. Without the profile, a regular file, there is no record to read: the five-minute check deletes it. A
// record that is there but cannot be read is an error wrapping ErrDamaged.
func ReadShare(profile string) (Share, ShareState, error) {
	profile, record, err := SharePaths(profile)
	if err != nil {
		return Share{}, ShareNone, err
	}
	if FileID(profile) == "" {
		return Share{}, ShareNone, nil
	}
	fields, exists, err := read(record)
	if err != nil || !exists {
		return Share{}, ShareNone, err
	}
	s, err := shareOf(record, fields)
	if err != nil {
		return Share{}, ShareNone, err
	}
	if id := FileID(profile); s.File == "" || id == "" || s.File != id {
		return s, ShareNone, nil
	}
	return s, ShareOK, nil
}

func shareOf(path string, fields []field) (Share, error) {
	var s Share
	for _, f := range fields {
		known := false
		for _, k := range shareKeys {
			if f.key != k.key {
				continue
			}
			known = true
			if f.value != "" && !k.form.MatchString(f.value) {
				return Share{}, damaged(path, "%s is not a value of its kind", f.key)
			}
			*k.of(&s) = f.value
		}
		if !known {
			s.other = append(s.other, f)
		}
	}
	for _, k := range shareKeys {
		if k.required && *k.of(&s) == "" {
			return Share{}, damaged(path, "it has no %s", k.key)
		}
	}
	return s, nil
}

// bytes is the record as it is written: share_id, name, serial, created, expires, remote and file always, as
// share_record_write of v1.0 wrote them, then the others that have a value, then the keys this version does not know.
func (s *Share) bytes() ([]byte, error) {
	var fields []field
	for i, k := range shareKeys {
		if v := *k.of(s); v != "" || i < 7 {
			fields = append(fields, field{k.key, v})
		}
	}
	return format(append(fields, s.other...))
}

// WriteShare writes the record of a kept profile, safely, once the profile is in place, and describing it. A record
// there that cannot be read is left as it is, and nothing is written. The caller holds the CA lock.
func WriteShare(profile string, s Share) error {
	profile, record, err := SharePaths(profile)
	if err != nil {
		return err
	}
	// The record there now is checked as a read checks it, values and all: one that cannot be read stays.
	fields, exists, err := read(record)
	if err != nil {
		return err
	}
	if exists {
		if _, err := shareOf(record, fields); err != nil {
			return err
		}
	}
	if s.File = FileID(profile); s.File == "" {
		return fmt.Errorf("%s is not a regular file", profile)
	}
	for _, k := range shareKeys {
		if v := *k.of(&s); (v == "" && k.required) || (v != "" && !k.form.MatchString(v)) {
			return fmt.Errorf("the record of %s cannot hold %s=%q", profile, k.key, v)
		}
	}
	data, err := s.bytes()
	if err != nil {
		return err
	}
	return write(record, data)
}

// SetShare changes fields of a record that describes its profile now. A key not known is refused.
func SetShare(profile string, values map[string]string) error {
	s, state, err := ReadShare(profile)
	if err != nil {
		return err
	}
	if state != ShareOK {
		return fmt.Errorf("%s has no record that describes it", profile)
	}
	for key, value := range values {
		found := false
		for _, k := range shareKeys {
			if k.key == key && key != "file" {
				*k.of(&s) = value
				found = true
			}
		}
		if !found {
			return fmt.Errorf("not a field of a share record: %q", key)
		}
	}
	return WriteShare(profile, s)
}
