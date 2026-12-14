// Package users is the users of a server and their profiles (G20, #130): a user is what the owner sells or gives, and
// a profile is the certificate of one of the user's devices. The number of profiles is the user's device limit.
//
// The store is one folder, root's only (/var/lib/darban/users): one file for each user, <ID>.json, holding the user
// and every profile of it, the plans in plans.json, and an index of which user holds each profile, profiles.index,
// that the core makes again from the users whenever it is not there. Each file is read strictly (H2), and written on
// the ledger layer of internal/ledger (H6): a temporary file beside it, synced, renamed over it, and the folder
// synced. A file that is there but cannot be read is left as it was, and is never replaced by an empty or new one.
// Writers take an exclusive lock on the folder's lock file, beside it, and the check of internal/identity runs under
// it, before anything is read for the verb (H3).
//
// The folder is made once, by Migrate, which makes every client the server has a user with one profile: until then
// there is no store, and nothing is written to one. docs/design/users-and-profiles.md has the rules.
package users

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/ledger"
	"github.com/MohZeh/Darban-OVPN/internal/strictjson"
)

// FormatVersion is the version of the files of the store. A backup records it (backup.Stores.Users).
const FormatVersion = 1

// Engine is the VPN engine of every user and profile today. The field is there so that a second engine could be
// added later without changing the parts the engines share.
const Engine = "openvpn"

// The limits of the store.
const (
	// MaxRecord is the most bytes of one user's file: room for MaxProfiles profiles.
	MaxRecord = 256 << 10
	// MaxProfiles is the most profiles a user has, removed ones included.
	MaxProfiles = 500
	// MaxPlansFile is the most bytes of plans.json: about 4,000 plans.
	MaxPlansFile = 1 << 20
	// MaxIndex is the most bytes of profiles.index: about 250,000 profiles.
	MaxIndex = 16 << 20
	// MaxVolume is the largest volume limit, in bytes: 1 EiB.
	MaxVolume = 1 << 60
	// MaxDays is the longest duration, in days.
	MaxDays = 36500
)

// The states of a user. G10 suspends and resumes; nothing here sets "suspended" yet.
const (
	Active    = "active"
	Suspended = "suspended"
)

// The states of a profile. A revoked profile's certificate is revoked, and the profile stays listed as revoked; a
// removed one is revoked too, and hidden from every list. Both keep counting usage until the end of the period (G21).
const (
	ProfileActive  = "active"
	ProfileRevoked = "revoked"
	ProfileRemoved = "removed"
)

// The volume resets: never, or every 30 days from the user's start.
const (
	ResetNever = "never"
	Reset30    = "30d"
)

// The starts of a user's duration: StartFirst waits for the first accepted connection, which G21 records once in
// Started; StartAt has its start in Started already, the time of creation or one the owner set.
const (
	StartFirst = "first"
	StartAt    = "at"
)

// Errors of the store; the refusals of the check are those of internal/identity.
var (
	// ErrNoStore is a verb that writes, before Migrate made the store.
	ErrNoStore = errors.New("no_store")
	// ErrInUse is a profile another user holds already.
	ErrInUse = errors.New("in_use")
)

// User is one user's file. ID is random and global; nothing is ever found or merged by name (H5).
type User struct {
	Format int    `json:"format"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	// Owner is the person (an agent or a buyer) whose user it is, or "" for the owner and operators'. Ownership stays
	// on person IDs, so it follows the person through a merge of several servers' directories.
	Owner   string `json:"owner,omitempty"`
	Engine  string `json:"engine"`
	Status  string `json:"status"`
	Version uint64 `json:"version"`
	Created int64  `json:"created"`
	// Plan is the base plan the user was made from, if any: it gave the defaults below, which may differ from it now.
	Plan string `json:"plan,omitempty"`
	// Volume is the bytes the user may move, download and upload together; 0 is no limit.
	Volume uint64 `json:"volume"`
	Reset  string `json:"reset"`
	// Duration is in days from the start; 0 is no limit.
	Duration int    `json:"duration"`
	Start    string `json:"start"`
	// Started is when the duration started, in seconds since the epoch: 0 while Start is StartFirst and the user has
	// not connected yet.
	Started  int64     `json:"started,omitempty"`
	Profiles []Profile `json:"profiles"`
}

// Profile is one certificate of a user. Its ID is the common name of the certificate (G5): there is no other.
type Profile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Engine string `json:"engine"`
	// CAID is the CA that issued the certificate (internal/cafile), "" for a client made before v1.1.
	CAID    string `json:"ca_id,omitempty"`
	Status  string `json:"status"`
	Created int64  `json:"created"`
	// Revoked is when the profile was revoked or removed; 0 while it is active.
	Revoked int64 `json:"revoked,omitempty"`
}

var (
	hexID     = regexp.MustCompile(`^[0-9a-f]{32}$`)
	caIDText  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	userFile  = regexp.MustCompile(`^([0-9a-f]{32})\.json$`)
	errFormat = errors.New("the format is not one this version knows")
)

// ValidID reports whether id has the shape of a user's or a plan's ID: 128 random bits as 32 hexadecimal digits.
func ValidID(id string) bool { return hexID.MatchString(id) }

// ValidName reports whether name can name a user, a profile or a plan: 1 to 64 characters of any script, none a
// control character, so none is ever a line break or a carriage return.
func ValidName(name string) bool { return utf8.ValidString(name) && ledger.NameText.MatchString(name) }

// Validate is called by strictjson on the user it decoded, so what was checked is what is used.
func (u *User) Validate() error {
	switch {
	case u.Format != FormatVersion:
		return errFormat
	case !ValidID(u.ID):
		return errors.New("the ID is not 32 hexadecimal digits")
	case !ValidName(u.Name):
		return errors.New("the name is not valid")
	case u.Owner != "" && !identity.ValidID(u.Owner):
		return errors.New("the owner is not a person's ID")
	case u.Engine != Engine:
		return fmt.Errorf("%q is not an engine", u.Engine)
	case u.Status != Active && u.Status != Suspended:
		return fmt.Errorf("%q is not a state of a user", u.Status)
	case u.Version < 1 || u.Created < 1:
		return errors.New("no version or no time of creation")
	case u.Plan != "" && !ValidID(u.Plan):
		return errors.New("the plan is not a plan's ID")
	case u.Volume > MaxVolume:
		return errors.New("the volume is too large")
	case u.Reset != ResetNever && u.Reset != Reset30:
		return fmt.Errorf("%q is not a reset", u.Reset)
	case u.Duration < 0 || u.Duration > MaxDays:
		return errors.New("the duration is out of range")
	case u.Start != StartFirst && u.Start != StartAt:
		return fmt.Errorf("%q is not a start", u.Start)
	case u.Started < 0 || u.Start == StartAt && u.Started < 1:
		return errors.New("the start has no time")
	case u.Profiles == nil:
		return errors.New("no list of profiles")
	case len(u.Profiles) > MaxProfiles:
		return fmt.Errorf("more than %d profiles", MaxProfiles)
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for i := range u.Profiles {
		p := &u.Profiles[i]
		if err := p.valid(); err != nil {
			return fmt.Errorf("profile %d: %w", i+1, err)
		}
		if ids[p.ID] {
			return fmt.Errorf("profile %d: the ID %s appears twice", i+1, p.ID)
		}
		ids[p.ID] = true
		if names[strings.ToLower(p.Name)] {
			return fmt.Errorf("profile %d: another profile of the user has the name", i+1)
		}
		names[strings.ToLower(p.Name)] = true
	}
	return nil
}

func (p *Profile) valid() error {
	switch {
	case !ledger.ValidID(p.ID):
		return errors.New("the ID is not a common name")
	case !ValidName(p.Name):
		return errors.New("the name is not valid")
	case p.Engine != Engine:
		return fmt.Errorf("%q is not an engine", p.Engine)
	case p.CAID != "" && !caIDText.MatchString(p.CAID):
		return errors.New("the CA is not a CA's ID")
	case p.Status != ProfileActive && p.Status != ProfileRevoked && p.Status != ProfileRemoved:
		return fmt.Errorf("%q is not a state of a profile", p.Status)
	case p.Created < 1 || p.Revoked < 0:
		return errors.New("no time of creation")
	case (p.Status == ProfileActive) != (p.Revoked == 0):
		return errors.New("the time of revocation does not match the state")
	}
	return nil
}

// ParseUser reads a user's file, strictly (H2), and checks it. Backup checks a member with it.
func ParseUser(data []byte) error {
	var u User
	return strictjson.Decode(data, &u)
}

// UserFile reports whether name is the name of a user's file in the store, and the user's ID.
func UserFile(name string) (string, bool) {
	m := userFile.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// Store is the users' folder Dir, and the only way to it.
type Store struct {
	Dir string
	// Identity is the identity directory: the check of every verb, and the persons who own users.
	Identity *identity.Store
	// Shares is the folder of the profiles kept on the server, whose records give the share IDs users.list searches
	// (internal/ledger, share); "" searches none.
	Shares string
	// Credit is the agents' credit file (G23); "" is credit.json beside Dir.
	Credit string
	Now    func() time.Time
}

func (s *Store) now() int64 {
	if s.Now != nil {
		return s.Now().Unix()
	}
	return time.Now().Unix()
}

func (s *Store) userPath(id string) string { return filepath.Join(s.Dir, id+".json") }
func (s *Store) lockPath() string          { return filepath.Clean(s.Dir) + ".lock" }

// exists reports whether the store was made. One that cannot be looked at is an error.
func (s *Store) exists() (bool, error) {
	info, err := os.Lstat(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, ledger.Damaged(s.Dir, "%v", err)
	}
	if !info.IsDir() {
		return false, ledger.Damaged(s.Dir, "not a folder")
	}
	return true, nil
}

// readUser reads the user id. Not there, it is ErrNotFound. There but not readable or not valid, it is an error that
// wraps ledger.ErrDamaged, and nothing may be written for it.
func (s *Store) readUser(id string) (*User, error) {
	if !ValidID(id) {
		return nil, identity.ErrNotFound
	}
	path := s.userPath(id)
	data, exists, err := ledger.ReadFile(path, MaxRecord)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, identity.ErrNotFound
	}
	var u User
	if err := strictjson.Decode(data, &u); err != nil {
		return nil, ledger.Damaged(path, "%v", err)
	}
	if u.ID != id {
		return nil, ledger.Damaged(path, "it holds another user")
	}
	return &u, nil
}

// encodeUser is a user's file, checked as readUser would check it.
func encodeUser(u *User) ([]byte, error) {
	if err := u.Validate(); err != nil {
		return nil, fmt.Errorf("the user would not be valid: %w", err)
	}
	data, err := json.Marshal(u)
	if err != nil {
		return nil, err
	}
	if len(data) >= MaxRecord {
		return nil, errors.New("the user would be too large")
	}
	return append(data, '\n'), nil
}

// writeUser writes a user's file the one safe way.
func (s *Store) writeUser(u *User) error {
	data, err := encodeUser(u)
	if err != nil {
		return err
	}
	return ledger.Write(s.userPath(u.ID), data)
}

// userIDs are the IDs of the users' files in the store, sorted.
func (s *Store) userIDs() ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ledger.Damaged(s.Dir, "%v", err)
	}
	var ids []string
	for _, e := range entries {
		if id, ok := UserFile(e.Name()); ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// all reads every user of the store, side by side. A user whose file cannot be read is not in users: its ID is in
// damaged, in order.
func (s *Store) all() (users []*User, damaged []string, err error) {
	ids, err := s.userIDs()
	if err != nil {
		return nil, nil, err
	}
	got := make([]*User, len(ids))
	work := make(chan int)
	done := make(chan struct{})
	workers := min(16, len(ids))
	for range workers {
		go func() {
			for i := range work {
				got[i], _ = s.readUser(ids[i])
			}
			done <- struct{}{}
		}()
	}
	for i := range ids {
		work <- i
	}
	close(work)
	for range workers {
		<-done
	}
	for i, u := range got {
		if u == nil {
			damaged = append(damaged, ids[i])
		} else {
			users = append(users, u)
		}
	}
	return users, damaged, nil
}

// newID is a random 128-bit ID; taken says whether one is in use already.
func newID(taken func(string) bool) (string, error) {
	for range 8 {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return "", err
		}
		if id := hex.EncodeToString(raw); !taken(id) {
			return id, nil
		}
	}
	return "", errors.New("no free ID could be made")
}

// cleanName is a name as it is kept: without spaces around it. One with a line break, a carriage return or any other
// control character is refused, so a name never reaches a line of a profile or of any record.
func cleanName(name string) (string, error) {
	// Refused before the spaces are trimmed, so "x\n" is never kept as "x".
	if strings.ContainsFunc(name, unicode.IsControl) {
		return "", fmt.Errorf("%w: a name holds a line break or another control character", identity.ErrInvalid)
	}
	name = strings.TrimSpace(name)
	if !ValidName(name) {
		return "", fmt.Errorf("%w: a name is 1 to 64 characters, none a control character", identity.ErrInvalid)
	}
	return name, nil
}

// changed marks u as changed: its version grows by one.
func changed(u *User) { u.Version++ }
