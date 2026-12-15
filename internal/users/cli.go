package users

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/ledger"
	"github.com/MohZeh/Darban-OVPN/internal/records"
)

// Usage is the part of darban-core's usage about users.
const Usage = `
darban-core users COMMAND --dir DIR --identity FILE [options]: the users, their profiles and the plans, for root on
this server. DIR is the users' folder, FILE the identity directory. "-" stands for an empty field.
  migrate --pki DIR --ledger DIR --server-serial HEX
           makes each client of the CA that no user holds a user with one profile; prints "made" when it made the
           store, then "adopted PROFILE USER", "revoked PROFILE" and "damaged CLIENT" for each
  merge-check --backup DIR
           prints "clash PROFILE USER OTHER" for each profile that a restore of the users in DIR would leave held by
           two users: USER holds it here (or came first in DIR), OTHER is the user of DIR that holds it too. Writes nothing
  list [--search TEXT] [--status active|suspended] [--page N] [--per-page N] [--shares DIR]
           prints "user ID STATUS PROFILES OWNER NAME" for each user of the page, then "page N PAGES TOTAL", then
           "damaged ID" for each user whose file cannot be read; TEXT is a user's ID, part of a name, a profile's
           ID, or the ID of a share of the files kept in DIR
  get --id USER
           prints "user ID STATUS OWNER PLAN VOLUME RESET DURATION START STARTED VERSION NAME", then
           "profile ID STATUS CA_ID NAME" for each profile that is not removed
  create --name NAME [--owner PERSON] [--plan PLAN] [--bytes N] [--days N] [--reset R] [--start S] [--profile CN --ledger DIR]
         [--profile-name NAME] [--caller CALLER]
           a user, with the profile of a certificate issued already, whose CA its record names; prints "user ID".
           --bytes, --days, --reset (never|30d) and --start (first|created) win over the plan's values. CALLER is
           who asked, checked again here as the machine interface checked them: root (the default), sales, or
           panel:PERSON or telegram:PERSON; an agent sells their own user from a plan opened for them, and pays its cost
  rename --id USER --name NAME
  set-volume --id USER --bytes N             0 is no limit
  set-duration --id USER --days N            0 is no limit
  create-check --name NAME [the options of create but --profile and --ledger]
           runs every check of create, and writes nothing: a refusal as create would give it, or no output
  add-volume --id USER --bytes N             N more bytes, on the volume as it is when the store is locked
  add-days --id USER --days N                N more days; both refuse a user with no limit to add to
           each prints "user ID VERSION", then "limit volume|duration NEW"
  addon-check --id USER --plan PLAN [--caller CALLER]
           runs every check of addon, and writes nothing: prints "name NAME" for each profile the add-on gives
  addon --id USER --plan PLAN [--caller CALLER] [--certs CN,CN... --names NAME,NAME... --ledger DIR]
           the add-on plan on the user: its volume and days added to the user's, and its profiles, the certificates
           issued for it, as many as it gives, with the names addon-check gave; prints "user ID VERSION", "limit volume
           BYTES" and "limit duration DAYS", then "charge ENTRY UNITS" when an agent paid for it
  set-start --id USER --start first|created|EPOCH
  set-reset --id USER --reset never|30d
  profile-name --id USER [--name NAME]
           prints "name NAME": the name profile-add would give one more profile now, NAME or the next of P1, P2...,
           or refuses as it would; asked before the certificate is issued
  profile-add --id USER --profile CN --ledger DIR [--name NAME]
  profile-rename [--id USER] --profile CN --name NAME
  profile-revoke [--id USER] --profile CN    after the engine revoked its certificate
  profile-remove [--id USER] --profile CN
  suspend --id USER, resume --id USER
           each prints "user ID VERSION"; a user's change of status is the same again, and changes nothing
  denied   one "denied CN" for each active profile of a suspended user: what the connection script refuses
  servable --profile CN
           whether the profile may be handed out now (H4): refused when its user holds it suspended, past their
           time, or the profile is not active; a certificate no user holds is the CA's to decide. Prints nothing
  plan-list
           prints "plan ID KIND VOLUME DURATION RESET START PROFILES NAME" for each plan
  plan-get --plan ID
  plan-create --name NAME --kind base|addon [--bytes N] [--days N] [--reset R] [--start first|created] [--profiles N] [--cost N]
  plan-update --plan ID --name NAME --kind base|addon [the same values]
           each prints the plan's line, then "cost ID UNITS" when the plan has a cost in the agents' units; --cost 0
           removes it, and plan-update without --cost leaves it as it is
  plan-remove --plan ID
  credit-get --agent PERSON
           prints "credit AGENT BALANCE CAP ACTIVE", CAP "-" for none, then "plan ID" for each plan opened for them
  credit-ledger --agent PERSON [--page N] [--per-page N]
           prints "entry ID TIME KIND UNITS BY ORDER PLAN USER" for each entry of the page, the latest first, then
           "page N PAGES TOTAL"
  credit-add --agent PERSON --units N
           prints the entry's line, then the credit's lines
  set-cap --agent PERSON --cap N|none
  set-plans --agent PERSON --plans ID,ID...|-
           each prints the credit's lines
  credit-merge --backup FILE
           merges the credit of a backup into this server's, as a restore does: an entry, an agent's terms or a cost
           only the backup has comes back; what this server has stays
A store or a record that cannot be read is "ERROR: damaged: PATH: REASON" with exit status 3, and is left as it was.
A refusal by the rules (no such user, a name with a control character, a profile another user holds, no store before
migrate, ...) is "REFUSED: REASON" with exit status 4. Other errors exit 1.
`

var errUsage = errors.New("usage")

// Run is darban-core users.
func Run(args []string, stdout, stderr io.Writer) int {
	err := run(args, stdout)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprint(stderr, Usage)
		return 2
	case errors.Is(err, ledger.ErrDamaged):
		fmt.Fprintf(stderr, "ERROR: %s\n", err)
		return 3
	case refusal(err):
		fmt.Fprintf(stderr, "REFUSED: %s\n", err)
		return 4
	}
	fmt.Fprintf(stderr, "ERROR: %s\n", err)
	return 1
}

func refusal(err error) bool {
	for _, e := range []error{identity.ErrForbidden, identity.ErrNotFound, identity.ErrInvalid, identity.ErrNotBuilt,
		identity.ErrUnknownVerb, ErrInUse, ErrNoStore, ErrNotServable, ErrEnded, ErrInsufficientCredit, ErrCapReached,
		ErrOrderUsed} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// commands are the options each command takes besides --dir and --identity: those it needs, then those it may have.
var commands = map[string][2][]string{
	"migrate":        {{"pki", "ledger", "server-serial"}, nil},
	"merge-check":    {{"backup"}, nil},
	"list":           {nil, {"search", "status", "page", "per-page", "shares"}},
	"get":            {{"id"}, nil},
	"create":         {{"name"}, {"owner", "plan", "profile", "ledger", "bytes", "days", "reset", "start", "profile-name", "caller"}},
	"create-check":   {{"name"}, {"owner", "plan", "bytes", "days", "reset", "start", "profile-name", "caller"}},
	"add-volume":     {{"id", "bytes"}, nil},
	"addon-check":    {{"id", "plan"}, {"caller"}},
	"addon":          {{"id", "plan"}, {"caller", "certs", "names", "ledger"}},
	"add-days":       {{"id", "days"}, nil},
	"rename":         {{"id", "name"}, nil},
	"set-volume":     {{"id", "bytes"}, nil},
	"set-duration":   {{"id", "days"}, nil},
	"set-start":      {{"id", "start"}, nil},
	"set-reset":      {{"id", "reset"}, nil},
	"profile-name":   {{"id"}, {"name"}},
	"profile-add":    {{"id", "profile", "ledger"}, {"name"}},
	"profile-rename": {{"profile", "name"}, {"id"}},
	"profile-revoke": {{"profile"}, {"id"}},
	"profile-remove": {{"profile"}, {"id"}},
	"servable":       {{"profile"}, nil},
	"suspend":        {{"id"}, nil},
	"resume":         {{"id"}, nil},
	"denied":         {nil, nil},
	"plan-list":      {nil, nil},
	"plan-get":       {{"plan"}, nil},
	"plan-create":    {{"name", "kind"}, {"bytes", "days", "reset", "start", "profiles", "cost"}},
	"plan-update":    {{"plan", "name", "kind"}, {"bytes", "days", "reset", "start", "profiles", "cost"}},
	"plan-remove":    {{"plan"}, nil},
	"credit-get":     {{"agent"}, nil},
	"credit-ledger":  {{"agent"}, {"page", "per-page"}},
	"credit-add":     {{"agent", "units"}, nil},
	"set-cap":        {{"agent", "cap"}, nil},
	"set-plans":      {{"agent", "plans"}, nil},
	"credit-merge":   {{"backup"}, nil},
}

var optionNames = []string{"dir", "identity", "backup", "pki", "ledger", "server-serial", "search", "status", "page", "per-page",
	"shares", "id", "name", "owner", "plan", "profile", "bytes", "days", "start", "reset", "kind", "profiles", "cost",
	"agent", "units", "cap", "plans", "profile-name", "caller", "certs", "names"}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	spec, ok := commands[args[0]]
	if !ok {
		return errUsage
	}
	flags := flag.NewFlagSet("users", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	opt := map[string]*string{}
	for _, name := range optionNames {
		opt[name] = flags.String(name, "", "")
	}
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return errUsage
	}
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	allowed := map[string]bool{"dir": true, "identity": true}
	for _, n := range append([]string{"dir", "identity"}, spec[0]...) {
		if !given[n] || *opt[n] == "" {
			return errUsage
		}
	}
	for _, n := range append(append([]string{}, spec[0]...), spec[1]...) {
		allowed[n] = true
	}
	for n := range given {
		if !allowed[n] {
			return errUsage
		}
	}
	o := func(n string) string { return *opt[n] }
	store := &Store{Dir: o("dir"), Identity: &identity.Store{Path: o("identity")}, Shares: o("shares")}
	root := identity.Request{Channel: identity.Root}
	w := records.NewWriter(stdout)
	changedUser := func(u UserView, err error) error {
		if err == nil {
			w.Write("user", u.ID, strconv.FormatUint(u.Version, 10))
		}
		return err
	}
	var err error
	switch args[0] {
	case "migrate":
		var m Migration
		if m, err = store.Migrate(root, Sources{PKI: o("pki"), Ledger: o("ledger"), ServerSerial: o("server-serial")}); err != nil {
			return err
		}
		if m.Made {
			w.Write("made")
		}
		for _, a := range m.Adopted {
			w.Write("adopted", a.Profile, a.User)
		}
		for _, p := range m.Revoked {
			w.Write("revoked", p)
		}
		for _, c := range m.Damaged {
			w.Write("damaged", c)
		}
	case "merge-check":
		var clashes []Clash
		if clashes, err = store.MergeClashes(o("backup")); err != nil {
			return err
		}
		for _, c := range clashes {
			w.Write("clash", c.Profile, c.Live, c.Backup)
		}
	case "list":
		q := Query{Search: o("search"), Status: o("status"), Page: 1}
		if given["page"] {
			if q.Page, err = number(o("page")); err != nil {
				return err
			}
		}
		if given["per-page"] {
			if q.PerPage, err = number(o("per-page")); err != nil {
				return err
			}
		}
		var page Page
		if page, err = store.List(root, q); err != nil {
			return err
		}
		for _, u := range page.Users {
			w.Write("user", u.ID, u.Status, strconv.Itoa(len(u.Profiles)), dash(u.Owner), u.Name)
		}
		w.Write("page", strconv.Itoa(page.Page), strconv.Itoa(page.Pages), strconv.Itoa(page.Total))
		for _, id := range page.Damaged {
			w.Write("damaged", id)
		}
	case "get":
		var u UserView
		if u, err = store.Get(root, o("id")); err != nil {
			return err
		}
		w.Write("user", u.ID, u.Status, dash(u.Owner), dash(u.Plan), strconv.FormatUint(u.Volume, 10), u.Reset,
			strconv.Itoa(u.Duration), u.Start, strconv.FormatInt(u.Started, 10), strconv.FormatUint(u.Version, 10), u.Name)
		for _, p := range u.Profiles {
			w.Write("profile", p.ID, p.Status, dash(p.CAID), p.Name)
		}
	case "create", "create-check":
		in := NewUser{Name: o("name"), Owner: o("owner"), Plan: o("plan"), Reset: o("reset"), Start: o("start")}
		if given["bytes"] {
			bytes, err := strconv.ParseUint(o("bytes"), 10, 64)
			if err != nil {
				return fmt.Errorf("%w: not a number of bytes: %q", identity.ErrInvalid, o("bytes"))
			}
			in.Volume = &bytes
		}
		if given["days"] {
			days, err := number(o("days"))
			if err != nil {
				return err
			}
			in.Duration = &days
		}
		if given["profile"] != given["ledger"] {
			return errUsage
		}
		by := root
		if given["caller"] {
			if by, err = caller(o("caller")); err != nil {
				return err
			}
		}
		if given["profile-name"] && !ValidName(o("profile-name")) {
			return fmt.Errorf("%w: not a name for a profile", identity.ErrInvalid)
		}
		if given["profile"] {
			p, err := newProfile(o("ledger"), o("profile"), o("profile-name"))
			if err != nil {
				return err
			}
			in.Profiles = []NewProfile{p}
		}
		if args[0] == "create-check" {
			err = store.CheckCreate(by, in)
			break
		}
		var u UserView
		if u, err = store.Create(by, in); err != nil {
			return err
		}
		w.Write("user", u.ID)
	case "rename":
		err = changedUser(store.Rename(root, o("id"), o("name")))
	case "set-volume":
		var bytes uint64
		if bytes, err = strconv.ParseUint(o("bytes"), 10, 64); err != nil {
			return fmt.Errorf("%w: not a number of bytes: %q", identity.ErrInvalid, o("bytes"))
		}
		err = changedUser(store.SetVolume(root, o("id"), bytes))
	case "add-volume":
		var bytes uint64
		if bytes, err = strconv.ParseUint(o("bytes"), 10, 64); err != nil {
			return fmt.Errorf("%w: not a number of bytes: %q", identity.ErrInvalid, o("bytes"))
		}
		var u UserView
		if u, err = store.AddVolume(root, o("id"), bytes); err != nil {
			return err
		}
		w.Write("user", u.ID, strconv.FormatUint(u.Version, 10))
		w.Write("limit", "volume", strconv.FormatUint(u.Volume, 10))
	case "addon-check", "addon":
		by := root
		if given["caller"] {
			if by, err = caller(o("caller")); err != nil {
				return err
			}
		}
		if args[0] == "addon-check" {
			var names []string
			if names, err = store.AddonCheck(by, o("id"), o("plan")); err != nil {
				return err
			}
			for _, n := range names {
				w.Write("name", n)
			}
			break
		}
		var profiles []NewProfile
		if given["certs"] || given["names"] {
			certs, names := strings.Split(o("certs"), ","), strings.Split(o("names"), ",")
			if !given["certs"] || !given["names"] || !given["ledger"] || len(certs) != len(names) {
				return errUsage
			}
			for i, cn := range certs {
				p, err := newProfile(o("ledger"), cn, names[i])
				if err != nil {
					return err
				}
				profiles = append(profiles, p)
			}
		}
		var u UserView
		var paid *Entry
		if u, paid, err = store.Addon(by, o("id"), o("plan"), profiles); err != nil {
			return err
		}
		w.Write("user", u.ID, strconv.FormatUint(u.Version, 10))
		w.Write("limit", "volume", strconv.FormatUint(u.Volume, 10))
		w.Write("limit", "duration", strconv.Itoa(u.Duration))
		if paid != nil {
			w.Write("charge", paid.ID, strconv.Itoa(paid.Units))
		}
	case "add-days":
		var days int
		if days, err = number(o("days")); err != nil {
			return err
		}
		var u UserView
		if u, err = store.AddDays(root, o("id"), days); err != nil {
			return err
		}
		w.Write("user", u.ID, strconv.FormatUint(u.Version, 10))
		w.Write("limit", "duration", strconv.Itoa(u.Duration))
	case "set-duration":
		var days int
		if days, err = number(o("days")); err != nil {
			return err
		}
		err = changedUser(store.SetDuration(root, o("id"), days))
	case "set-start":
		start, at := o("start"), int64(0)
		if start != StartFirst && start != StartCreated {
			if at, err = strconv.ParseInt(start, 10, 64); err != nil {
				return fmt.Errorf("%w: %q is not a start", identity.ErrInvalid, start)
			}
			start = StartAt
		}
		err = changedUser(store.SetStart(root, o("id"), start, at))
	case "set-reset":
		err = changedUser(store.SetReset(root, o("id"), o("reset")))
	case "profile-name":
		var name string
		if name, err = store.ProfileName(root, o("id"), o("name")); err != nil {
			return err
		}
		w.Write("name", name)
	case "profile-add":
		p, err := newProfile(o("ledger"), o("profile"), o("name"))
		if err != nil {
			return err
		}
		err = changedUser(store.AddProfile(root, o("id"), p))
		if err != nil {
			return err
		}
	case "profile-rename":
		err = changedUser(store.RenameProfile(root, o("id"), o("profile"), o("name")))
	case "profile-revoke":
		err = changedUser(store.RevokeProfile(root, o("id"), o("profile")))
	case "profile-remove":
		err = changedUser(store.RemoveProfile(root, o("id"), o("profile")))
	case "servable":
		_, err = store.Servable(o("profile"))
	case "suspend":
		err = changedUser(store.Suspend(root, o("id")))
	case "resume":
		err = changedUser(store.Resume(root, o("id")))
	case "denied":
		var denied []string
		if denied, err = store.Denied(); err != nil {
			return err
		}
		for _, cn := range denied {
			w.Write("denied", cn)
		}
	case "plan-list":
		var plans []Plan
		if plans, err = store.Plans(root); err != nil {
			return err
		}
		for _, p := range plans {
			writePlan(w, p)
		}
	case "plan-get":
		var p Plan
		if p, err = store.GetPlan(root, o("plan")); err != nil {
			return err
		}
		writePlan(w, p)
	case "plan-create", "plan-update":
		v, err := planValues(o, given)
		if err != nil {
			return err
		}
		var p Plan
		if args[0] == "plan-create" {
			p, err = store.CreatePlan(root, v)
		} else {
			p, err = store.UpdatePlan(root, o("plan"), v)
		}
		if err != nil {
			return err
		}
		writePlan(w, p)
	case "plan-remove":
		err = store.RemovePlan(root, o("plan"))
	case "credit-get":
		var c CreditView
		if c, err = store.CreditGet(root, o("agent")); err != nil {
			return err
		}
		writeCredit(w, c)
	case "credit-ledger":
		page, per := 0, 0
		if given["page"] {
			if page, err = number(o("page")); err != nil {
				return err
			}
		}
		if given["per-page"] {
			if per, err = number(o("per-page")); err != nil {
				return err
			}
		}
		var l LedgerPage
		if l, err = store.CreditLedger(root, o("agent"), page, per); err != nil {
			return err
		}
		for _, e := range l.Entries {
			writeEntry(w, e)
		}
		w.Write("page", strconv.Itoa(l.Page), strconv.Itoa(l.Pages), strconv.Itoa(l.Total))
	case "credit-add":
		units, err := number(o("units"))
		if err != nil {
			return err
		}
		e, c, err := store.CreditAdd(root, o("agent"), units, "")
		if err != nil {
			return err
		}
		writeEntry(w, e)
		writeCredit(w, c)
	case "set-cap":
		var limit *int
		if o("cap") != "none" {
			n, err := number(o("cap"))
			if err != nil {
				return err
			}
			limit = &n
		}
		var c CreditView
		if c, err = store.SetCap(root, o("agent"), limit); err != nil {
			return err
		}
		writeCredit(w, c)
	case "set-plans":
		plans := []string{}
		if o("plans") != "-" {
			plans = strings.Split(o("plans"), ",")
		}
		var c CreditView
		if c, err = store.SetPlans(root, o("agent"), plans); err != nil {
			return err
		}
		writeCredit(w, c)
	case "credit-merge":
		err = store.MergeCredit(o("backup"))
	}
	if err != nil {
		return err
	}
	return w.Flush()
}

// newProfile is the profile of a certificate the engine has issued already: the CA comes from the client's record,
// where it was written when the client was made (G5). A record that cannot be read is left as it is.
func newProfile(ledgerDir, cn, name string) (NewProfile, error) {
	if !ledger.ValidID(cn) {
		return NewProfile{}, fmt.Errorf("%w: %q is not the common name of a certificate", identity.ErrInvalid, cn)
	}
	record, _, err := ledger.ReadClient(ledgerDir, cn)
	if err != nil {
		return NewProfile{}, err
	}
	return NewProfile{ID: cn, CAID: record.CAID, Name: name}, nil
}

func planValues(o func(string) string, given map[string]bool) (PlanValues, error) {
	v := PlanValues{Name: o("name"), Kind: o("kind"), Reset: o("reset"), Start: o("start")}
	if v.Kind == Base {
		if !given["reset"] {
			v.Reset = ResetNever
		}
		if !given["start"] {
			v.Start = StartFirst
		}
		v.Profiles = 1
	}
	var err error
	if given["bytes"] {
		if v.Volume, err = strconv.ParseUint(o("bytes"), 10, 64); err != nil {
			return v, fmt.Errorf("%w: not a number of bytes: %q", identity.ErrInvalid, o("bytes"))
		}
	}
	if given["days"] {
		if v.Duration, err = number(o("days")); err != nil {
			return v, err
		}
	}
	if given["profiles"] {
		if v.Profiles, err = number(o("profiles")); err != nil {
			return v, err
		}
	}
	if given["cost"] {
		cost, err := number(o("cost"))
		if err != nil {
			return v, err
		}
		v.Cost = &cost
	}
	return v, nil
}

// writePlan is a plan's line, then its cost's when it has one.
func writePlan(w *records.Writer, p Plan) {
	w.Write("plan", p.ID, p.Kind, strconv.FormatUint(p.Volume, 10), strconv.Itoa(p.Duration), dash(p.Reset),
		dash(p.Start), strconv.Itoa(p.Profiles), p.Name)
	if p.Cost > 0 {
		w.Write("cost", p.ID, strconv.Itoa(p.Cost))
	}
}

// writeCredit is an agent's credit: its line, then a line for each plan opened for them.
func writeCredit(w *records.Writer, c CreditView) {
	limit := "-"
	if c.Cap != nil {
		limit = strconv.Itoa(*c.Cap)
	}
	w.Write("credit", c.Agent, strconv.Itoa(c.Balance), limit, strconv.Itoa(c.ActiveUsers))
	for _, p := range c.Plans {
		w.Write("plan", p)
	}
}

// writeEntry is one entry of the ledger.
func writeEntry(w *records.Writer, e Entry) {
	w.Write("entry", e.ID, strconv.FormatInt(e.Time, 10), e.Kind, strconv.Itoa(e.Units), e.By, dash(e.Order),
		dash(e.Plan), dash(e.User))
}

// number is a whole number of at most nine digits.
func number(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || len(s) > 9 {
		return 0, fmt.Errorf("%w: not a number: %q", identity.ErrInvalid, s)
	}
	return n, nil
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// caller is the request of --caller: root, sales, or a person on the panel or through Telegram. The machine interface
// gives it, so a verb it admitted for a caller is checked here again, under the users' lock, for the same caller.
func caller(text string) (identity.Request, error) {
	switch text {
	case "root":
		return identity.Request{Channel: identity.Root}, nil
	case "sales":
		return identity.Request{Channel: identity.Telegram, Actor: identity.Actor{Service: identity.Sales}}, nil
	}
	channel, person, ok := strings.Cut(text, ":")
	if !ok || !identity.ValidID(person) || channel != string(identity.Panel) && channel != string(identity.Telegram) {
		return identity.Request{}, errUsage
	}
	return identity.Request{Channel: identity.Channel(channel), Actor: identity.Actor{Person: person}}, nil
}
