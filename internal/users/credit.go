package users

// The agents' credit (G23, docs/design/agent-credit.md): one file per server, beside the users' folder, written under
// the users' lock. It holds, for each agent, the cap on their active users and the plans the owner opened for them;
// the cost of each plan in units; and the ledger, every change of a balance, oldest first. A balance is the sum of the
// agent's entries, worked out each time: the ledger is the truth, and nothing else holds a balance.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/ledger"
	"github.com/MohZeh/Darban-OVPN/internal/strictjson"
)

// CreditFormat is the version of the credit file. A backup records it (backup.Stores.Credit).
const CreditFormat = 1

// The limits of the credit.
const (
	// MaxCredit is the most bytes of the credit file: about 70,000 entries.
	MaxCredit = 16 << 20
	// MaxUnits is the most units one entry or one cost holds.
	MaxUnits = 1_000_000
	// MaxCap is the largest cap on an agent's active users.
	MaxCap = 100_000
	// MaxAgentPlans is the most plans opened for one agent.
	MaxAgentPlans = 1000
)

// The kinds of a ledger entry: units added by the owner, root or sales; taken by a sale, an add-on or a renewal; or
// given back by the repair of a sale that stopped before what it paid for was written.
const (
	KindAdded    = "added"
	KindTaken    = "taken"
	KindReversed = "reversed"
)

// The non-person values of an entry's By.
const (
	ByRoot  = "root"
	BySales = "sales"
)

// The refusals of the credit.
var (
	// ErrInsufficientCredit: the agent's balance is short of the cost; nothing was taken.
	ErrInsufficientCredit = errors.New("insufficient_credit")
	// ErrCapReached: the agent has as many active users as their cap allows.
	ErrCapReached = errors.New("agent_cap_reached")
	// ErrCreditFull: one more entry would make the credit file larger than MaxCredit; nothing was taken.
	ErrCreditFull = errors.New("credit_full")
	// ErrOrderUsed: an order ID the ledger holds already, for another agent or another number of units.
	ErrOrderUsed = errors.New("order_used")
)

// Terms are what the owner gives one agent: a cap on their active users, or none, and the plans they may sell.
type Terms struct {
	Agent   string   `json:"agent"`
	Cap     *int     `json:"cap,omitempty"`
	Plans   []string `json:"plans"`
	Version uint64   `json:"version"`
}

// Cost is the cost of a plan in units, 1 or more.
type Cost struct {
	Plan  string `json:"plan"`
	Units int    `json:"units"`
}

// Entry is one change of an agent's balance. ID is random and global, so the ledgers of several servers, or of a
// backup and a server, merge by it. No token, key, link or free name is ever in an entry.
type Entry struct {
	ID    string `json:"id"`
	Time  int64  `json:"time"`
	Agent string `json:"agent"`
	Kind  string `json:"kind"`
	Units int    `json:"units"`
	// By is ByRoot, BySales or a person's ID.
	By string `json:"by"`
	// Order is the order ID of a payment, on an entry sales added: unique in the ledger.
	Order string `json:"order,omitempty"`
	// Plan, User and Version are a taken entry's: the plan sold, the user it was for, and the version the user has
	// once what was paid for is written.
	Plan    string `json:"plan,omitempty"`
	User    string `json:"user,omitempty"`
	Version uint64 `json:"version,omitempty"`
	// Reverses is a reversed entry's: the taken entry it gives back.
	Reverses string `json:"reverses,omitempty"`
}

// creditFile is credit.json.
type creditFile struct {
	Format  int     `json:"format"`
	Agents  []Terms `json:"agents"`
	Costs   []Cost  `json:"costs"`
	Entries []Entry `json:"entries"`
	// Pending is the ID of the taken entry the last charge on this server wrote, until a later write of the credit
	// finds its user written; "" when there is none. Only that entry is ever repaired: an entry that came back from
	// a backup is never one, whatever its place in the ledger.
	Pending string `json:"pending,omitempty"`
}

// orderForm is the form of an order ID: that of a request_id of the machine interface, which sales sends as it.
var orderForm = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// ValidOrder reports whether order can be the order ID of a payment.
func ValidOrder(order string) bool { return orderForm.MatchString(order) }

// Validate is called by strictjson on the credit it decoded, so what was checked is what is used.
func (f *creditFile) Validate() error {
	if f.Format != CreditFormat {
		return errFormat
	}
	if f.Agents == nil || f.Costs == nil || f.Entries == nil {
		return errors.New("a list is missing")
	}
	agents := map[string]bool{}
	for i := range f.Agents {
		t := &f.Agents[i]
		if err := t.valid(); err != nil {
			return fmt.Errorf("agent %d: %w", i+1, err)
		}
		if agents[t.Agent] {
			return fmt.Errorf("agent %d: the agent %s appears twice", i+1, t.Agent)
		}
		agents[t.Agent] = true
	}
	plans := map[string]bool{}
	for i, c := range f.Costs {
		switch {
		case !ValidID(c.Plan):
			return fmt.Errorf("cost %d: not a plan's ID", i+1)
		case c.Units < 1 || c.Units > MaxUnits:
			return fmt.Errorf("cost %d: units out of range", i+1)
		case plans[c.Plan]:
			return fmt.Errorf("cost %d: the plan %s appears twice", i+1, c.Plan)
		}
		plans[c.Plan] = true
	}
	ids, orders, taken, reversed := map[string]bool{}, map[string]bool{}, map[string]*Entry{}, map[string]bool{}
	for i := range f.Entries {
		e := &f.Entries[i]
		if err := e.valid(); err != nil {
			return fmt.Errorf("entry %d: %w", i+1, err)
		}
		if ids[e.ID] {
			return fmt.Errorf("entry %d: the ID %s appears twice", i+1, e.ID)
		}
		ids[e.ID] = true
		if e.Order != "" {
			if orders[e.Order] {
				return fmt.Errorf("entry %d: the order %s appears twice", i+1, e.Order)
			}
			orders[e.Order] = true
		}
		switch e.Kind {
		case KindTaken:
			taken[e.ID] = e
		case KindReversed:
			t := taken[e.Reverses]
			if t == nil || t.Agent != e.Agent || t.Units != e.Units || reversed[e.Reverses] {
				return fmt.Errorf("entry %d: it reverses no earlier taken entry of the agent, once", i+1)
			}
			reversed[e.Reverses] = true
		}
	}
	if f.Pending != "" && (taken[f.Pending] == nil || reversed[f.Pending]) {
		return errors.New("the pending charge is no taken entry, or was given back")
	}
	return nil
}

func (t *Terms) valid() error {
	switch {
	case !identity.ValidID(t.Agent):
		return errors.New("not a person's ID")
	case t.Cap != nil && (*t.Cap < 0 || *t.Cap > MaxCap):
		return errors.New("the cap is out of range")
	case t.Plans == nil:
		return errors.New("no list of plans")
	case len(t.Plans) > MaxAgentPlans:
		return fmt.Errorf("more than %d plans", MaxAgentPlans)
	case t.Version < 1:
		return errors.New("no version")
	}
	seen := map[string]bool{}
	for _, p := range t.Plans {
		if !ValidID(p) || seen[p] {
			return errors.New("a plan is not a plan's ID, or appears twice")
		}
		seen[p] = true
	}
	return nil
}

func (e *Entry) valid() error {
	switch {
	case !ValidID(e.ID):
		return errors.New("the ID is not 32 hexadecimal digits")
	case e.Time < 1:
		return errors.New("no time")
	case !identity.ValidID(e.Agent):
		return errors.New("the agent is not a person's ID")
	case e.Units < 1 || e.Units > MaxUnits:
		return errors.New("units out of range")
	case e.By != ByRoot && e.By != BySales && !identity.ValidID(e.By):
		return errors.New("by no one known")
	case e.Order != "" && (e.Kind != KindAdded || e.By != BySales || !ValidOrder(e.Order)):
		return errors.New("an order goes only on units sales added")
	case e.Kind == KindAdded && e.By == BySales && e.Order == "":
		return errors.New("units sales added carry their order")
	}
	switch e.Kind {
	case KindAdded:
		if e.Plan != "" || e.User != "" || e.Version != 0 || e.Reverses != "" {
			return errors.New("added units name no plan, user or entry")
		}
	case KindTaken:
		if !ValidID(e.Plan) || !ValidID(e.User) || e.Version < 1 || e.Reverses != "" {
			return errors.New("taken units name their plan, their user and its version")
		}
	case KindReversed:
		if !ValidID(e.Reverses) || e.Plan != "" || e.User != "" || e.Version != 0 {
			return errors.New("reversed units name only the entry they give back")
		}
	default:
		return fmt.Errorf("%q is not a kind of entry", e.Kind)
	}
	return nil
}

// ParseCredit reads a credit file, strictly (H2), and checks it. Backup checks a member with it.
func ParseCredit(data []byte) error {
	_, err := parseCredit(data)
	return err
}

func parseCredit(data []byte) (*creditFile, error) {
	if len(data) > MaxCredit {
		return nil, fmt.Errorf("larger than %d bytes", MaxCredit)
	}
	var f creditFile
	if err := strictjson.Decode(data, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

func emptyCredit() *creditFile {
	return &creditFile{Format: CreditFormat, Agents: []Terms{}, Costs: []Cost{}, Entries: []Entry{}}
}

// CreditPath is the credit file: Credit, or credit.json beside the users' folder.
func (s *Store) CreditPath() string {
	if s.Credit != "" {
		return s.Credit
	}
	return filepath.Join(filepath.Dir(filepath.Clean(s.Dir)), "credit.json")
}

// loadCredit reads the credit. Not there, there is none. There but not readable, it is an error wrapping
// ledger.ErrDamaged, and nothing may be written.
func (s *Store) loadCredit() (*creditFile, error) {
	path := s.CreditPath()
	data, exists, err := ledger.ReadFile(path, MaxCredit)
	if err != nil {
		return nil, err
	}
	if !exists {
		return emptyCredit(), nil
	}
	f, err := parseCredit(data)
	if err != nil {
		return nil, ledger.Damaged(path, "%v", err)
	}
	return f, nil
}

// saveCredit writes the credit the one safe way. One that would pass MaxCredit is ErrCreditFull, and nothing is
// written.
func (s *Store) saveCredit(f *creditFile) error {
	if err := f.Validate(); err != nil {
		return fmt.Errorf("the credit would not be valid: %w", err)
	}
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if len(data) >= MaxCredit {
		return fmt.Errorf("%w: the credit file would pass %d bytes", ErrCreditFull, MaxCredit)
	}
	return ledger.Write(s.CreditPath(), append(data, '\n'))
}

// terms are the agent's terms in f, or nil.
func (f *creditFile) terms(agent string) *Terms {
	for i := range f.Agents {
		if f.Agents[i].Agent == agent {
			return &f.Agents[i]
		}
	}
	return nil
}

// cost is the plan's cost in f, 0 for none.
func (f *creditFile) cost(plan string) int {
	for _, c := range f.Costs {
		if c.Plan == plan {
			return c.Units
		}
	}
	return 0
}

// setCost sets the plan's cost in f; 0 removes it.
func (f *creditFile) setCost(plan string, units int) {
	for i := range f.Costs {
		if f.Costs[i].Plan == plan {
			if units == 0 {
				f.Costs = append(f.Costs[:i], f.Costs[i+1:]...)
			} else {
				f.Costs[i].Units = units
			}
			return
		}
	}
	if units > 0 {
		f.Costs = append(f.Costs, Cost{Plan: plan, Units: units})
		sort.Slice(f.Costs, func(i, j int) bool { return f.Costs[i].Plan < f.Costs[j].Plan })
	}
}

// balance is the agent's balance: the sum of their entries.
func (f *creditFile) balance(agent string) int {
	sum := 0
	for _, e := range f.Entries {
		if e.Agent != agent {
			continue
		}
		if e.Kind == KindTaken {
			sum -= e.Units
		} else {
			sum += e.Units
		}
	}
	return sum
}

// entry is the entry with the ID, or nil.
func (f *creditFile) entry(id string) *Entry {
	for i := range f.Entries {
		if f.Entries[i].ID == id {
			return &f.Entries[i]
		}
	}
	return nil
}

// newEntry is e with a fresh random ID and the time now, appended to f.
func (s *Store) newEntry(f *creditFile, e Entry) (Entry, error) {
	id, err := newID(func(id string) bool { return f.entry(id) != nil })
	if err != nil {
		return Entry{}, err
	}
	e.ID, e.Time = id, s.now()
	f.Entries = append(f.Entries, e)
	return e, nil
}

// repair gives back the units of a charge that stopped before what it paid for was written: the pending entry, when
// its user is not there, or has a lower version than the entry names. A charge writes its entry, marked pending, before
// the user, under the users' lock, and every write of the credit repairs first, so the pending entry is the only one
// that can need it. An entry merged from a backup is never pending: its user may come later in the same restore.
// Called under the users' lock. A user whose file cannot be read stops it, and nothing is reversed. It reports whether
// f changed in a way that must be written; a pending mark found landed is dropped, and goes with the next write.
func (s *Store) repair(f *creditFile) (bool, error) {
	if f.Pending == "" {
		return false, nil
	}
	e := f.entry(f.Pending)
	if e == nil {
		// Validate refuses a file like this one, so it is never read.
		return false, fmt.Errorf("the pending charge %s is not in the ledger", f.Pending)
	}
	u, err := s.readUser(e.User)
	switch {
	case errors.Is(err, identity.ErrNotFound):
	case err != nil:
		return false, err
	case u.Version >= e.Version:
		f.Pending = ""
		return false, nil
	}
	taken := *e
	f.Pending = ""
	_, err = s.newEntry(f, Entry{Agent: taken.Agent, Kind: KindReversed, Units: taken.Units, By: ByRoot, Reverses: taken.ID})
	return err == nil, err
}

// creditTx runs fn under the users' lock, after the check of verb for req (H3), on the credit as it is then, repaired
// first. When fn reports a change, or the repair made one, the credit is written. The users' store need not be made:
// an owner gives credit before any user is sold.
func (s *Store) creditTx(req identity.Request, verb string, fn func(identity.Decision, *creditFile) (bool, error)) error {
	if err := os.MkdirAll(filepath.Dir(filepath.Clean(s.Dir)), 0o700); err != nil {
		return err
	}
	unlock, err := lock(s.lockPath())
	if err != nil {
		return err
	}
	defer unlock()
	d, err := s.Identity.Check(req, verb)
	if err != nil {
		return err
	}
	f, err := s.loadCredit()
	if err != nil {
		return err
	}
	repaired, err := s.repair(f)
	if err != nil {
		return err
	}
	changed, err := fn(d, f)
	if (changed && err == nil) || repaired {
		if serr := s.saveCredit(f); serr != nil && err == nil {
			err = serr
		}
	}
	return err
}

// MergeCredit is a restore of the credit of a backup, under the users' lock: every entry this server has stays, and
// one only the backup has comes back, by ID, unless its order ID is one this server holds; for each agent the terms
// with the higher version win, this server's on a tie; a cost this server has stays, and one only the backup has
// comes back. Run again with the same backup, it changes nothing more.
func (s *Store) MergeCredit(backup string) error {
	data, exists, err := ledger.ReadFile(backup, MaxCredit)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%w: %s is not there", identity.ErrNotFound, backup)
	}
	theirs, err := parseCredit(data)
	if err != nil {
		return ledger.Damaged(backup, "%v", err)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Clean(s.Dir)), 0o700); err != nil {
		return err
	}
	unlock, err := lock(s.lockPath())
	if err != nil {
		return err
	}
	defer unlock()
	ours, err := s.loadCredit()
	if err != nil {
		return err
	}
	merged := mergeCredit(ours, theirs)
	if err := merged.Validate(); err != nil {
		return ledger.Damaged(backup, "it does not merge with this server's credit: %v", err)
	}
	return s.saveCredit(merged)
}

func mergeCredit(ours, theirs *creditFile) *creditFile {
	out := emptyCredit()
	out.Entries = append(out.Entries, ours.Entries...)
	// A charge of this server that stopped stays this server's to repair; the backup's pending mark is not this
	// server's, and its entry is a part of the history like any other.
	out.Pending = ours.Pending
	ids, orders := map[string]bool{}, map[string]bool{}
	for _, e := range ours.Entries {
		ids[e.ID] = true
		if e.Order != "" {
			orders[e.Order] = true
		}
	}
	reversed := map[string]bool{}
	for _, e := range ours.Entries {
		if e.Kind == KindReversed {
			reversed[e.Reverses] = true
		}
	}
	for _, e := range theirs.Entries {
		switch {
		case ids[e.ID], e.Order != "" && orders[e.Order]:
		case e.Kind == KindReversed && (reversed[e.Reverses] || !ids[e.Reverses]):
		default:
			out.Entries = append(out.Entries, e)
			ids[e.ID] = true
			if e.Kind == KindReversed {
				reversed[e.Reverses] = true
			}
		}
	}
	out.Agents = append(out.Agents, ours.Agents...)
	for _, t := range theirs.Agents {
		if mine := out.terms(t.Agent); mine == nil {
			out.Agents = append(out.Agents, t)
		} else if t.Version > mine.Version {
			*mine = t
		}
	}
	sort.Slice(out.Agents, func(i, j int) bool { return out.Agents[i].Agent < out.Agents[j].Agent })
	out.Costs = append(out.Costs, ours.Costs...)
	for _, c := range theirs.Costs {
		if out.cost(c.Plan) == 0 {
			out.setCost(c.Plan, c.Units)
		}
	}
	return out
}
