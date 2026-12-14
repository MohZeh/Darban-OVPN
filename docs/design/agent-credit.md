# Agent credit (G23)

An agent sells users on the owner's fixed terms, and pays for each sale in units from a balance the owner, or the bot's
`sales` after a payment, fills. The code is in `internal/users` (`credit.go`, `creditverbs.go`), which keeps the users a sale makes; root
reaches it over SSH with `darban-core users credit-get`, `credit-ledger`, `credit-add`, `set-cap` and `set-plans`, and
the panel and the bot through `api/v1` (`docs/design/machine-api.md`).

## What an agent may do

- Sell a user from a base plan the owner opened for them (`users.create` with that plan). The user is theirs.
- Put an add-on the owner opened for them on one of their own users (`users.addon`).
- Renew one of their own users from a base plan opened for them (G10's `users.renew`, when it lands).
- Read their own balance, cap, plans and ledger.

Each of these takes the plan's cost in units. An agent never sets a user's volume, duration, start or reset by value,
never adds a profile outside an add-on, and never reaches another agent's users: those are `not_found`, the same
answer as for a user that is not there (H5). Revoking a profile, or a user's values going down, never returns units.

The owner and operators keep every verb they have. A user they make for an agent, or a value they change on one, takes
no units: they are the owner's side. Such a user counts toward the agent's cap all the same.

## The store

- One file per server, `/var/lib/darban/credit.json`, mode 0600, root's only. Only `internal/users` reads or writes it.
- It is read strictly (H2): a typed struct, unknown keys, keys twice and keys that differ only in letter case refused,
  and every entry checked before anything uses it. A file that is there but cannot be read stops every verb that
  wants it, and is left as it was; it is never replaced by an empty or a new one. A file that is not there is no agent
  with credit, no cost and no entry.
- It is written on the ledger layer of `internal/ledger`: a temporary file beside it, synced, renamed over it, and the
  folder synced. Its writers hold **the users' lock** (`/var/lib/darban/users.lock`), the lock of `internal/users`:
  a sale reads the plan, the agent's users, the balance and the cap, and writes the ledger and the user, under one
  lock. The credit store adds no lock to the order of `docs/design/jobs.md`.
- `format` is the version of the file (1). A backup records it in its manifest, under `stores.credit`.
- At most 16 MiB: about 70,000 entries, years of sales at the scale baseline (1,000 users). A change that would pass it
  is refused, `unavailable`, and nothing is taken. Folding old entries into one is a later change, not this one.

The file holds:

| Part | What |
| --- | --- |
| `agents` | For each agent by person ID: `cap` (none, or the most active users), `plans` (the plans opened for them, by ID), `version`. |
| `costs` | For each plan by ID: its cost in units, 1 or more. A plan with no cost is sold by no agent. |
| `entries` | The ledger, oldest first. |
| `pending` | The ID of the `taken` entry the last charge on this server wrote, until a later write finds its user written; absent when there is none. |

The plans stay in `plans.json`, whose format does not change: a cost is the agents' business, kept with their credit.
`plans.create` and `plans.update` take a `cost` (api/v1 has it already; over SSH `plan-create --cost N`) and write it
here, under the users' lock with the plans; `plans.list` and `plans.get` show it. A plan removed takes its cost with it; an agent's list of plans keeps its ID, which no sale can use any more.

## A ledger entry

| Field | Meaning |
| --- | --- |
| `id` | 128 random bits, as 32 hexadecimal digits. Global: entries of several servers merge by it. |
| `time` | Seconds since the epoch. |
| `agent` | The agent's person ID. |
| `kind` | `added`, `taken` or `reversed`. |
| `units` | 1 or more; `taken` subtracts them, the others add them. |
| `by` | `root`, a person's ID, or `sales`. |
| `order` | `added` by `sales` only: the order ID of the payment, unique in the ledger. |
| `plan`, `user`, `version` | `taken` only: the plan sold, the user it was for, and the version the user has once the sale is written. |
| `reverses` | `reversed` only: the ID of the `taken` entry it gives back. |

No token, key, link address, password or free name of a user is ever in an entry; names are looked up by ID when shown.

## Decisions

### The ledger is the truth; a balance is derived from it

An agent's balance is the sum of their entries, worked out each time it is read. Nothing else holds it, so no stored
balance can disagree with the history, and a merge of two ledgers (a restore, or later several servers) needs no rule
for balances: it merges entries by ID, and the balances follow. Summing tens of thousands of integers under the lock is
nothing next to the write that follows.

### What a sale costs

The cost of a plan when it is sold. The entry records the units taken, so a cost the owner changes later changes no
past entry, takes nothing more and gives nothing back. An add-on costs the same for every user: its cost is the owner's
fixed term, as its volume and days are, and a price that depends on the user would be a term the agent cannot read off
the list. A renewal costs the base plan's cost, the plan it renews from.

### Who counts toward the cap

At the moment of a sale, the agent's users whose time has not ended and who hold at least one profile that is not
revoked or removed. A suspended user counts: suspending is not ending, and a resume must not take the agent over the
cap. A user whose time waits for its first connection counts. The sale is refused, `agent_cap_reached`, when that many
are as many as the cap or more; the user being sold is not one of them yet. An add-on and a renewal make no new user,
and are not refused by the cap; a renewal brings an ended user back, so it is refused when the cap is full without it.
A cap lowered below what is active refuses new sales and ends nobody.

### Where the cost is taken, and when

Units are taken only when what they pay for is written, never before:

1. Before a certificate is issued, under the CA lock, `create-check` checks everything a sale needs: the plan is a
   base plan opened for the agent, it has a cost, the balance covers it, and the cap allows one more. A refusal issues
   nothing.
2. The certificate is issued (`engine_issue`).
3. Under the users' lock, `darban-core users create` checks all of it again (N30-13, rule 3), then writes, in this
   order: the `taken` entry, which names the user's new ID and version, marked pending; the index; the user's file.

The machine interface runs `darban user create` with `--caller` (`panel:PERSON`, `telegram:PERSON`, `sales` or
`root`), which `create-check` and `create` pass to `darban-core users`: the check of `internal/identity` runs again there,
under the users' lock, for the person who asked, so an agent's sale is checked and charged as that agent. Its refusals
keep their names through the result document: `insufficient_credit` and `agent_cap_reached` (the action's 45 and 46,
`docs/design/actions-and-screens.md`), `not_found` for a plan not opened. An agent gives as many profiles as the plan's
user starts with, at most (one when the plan says none); the first is in the sale, and each further one is added as
`profiles.add` adds one, with no other cost.

Every path that takes units (a sale, an add-on, a renewal) holds the CA lock from step 1 to step 3, so between the
check and the taking no other path can lower the balance. `agents.credit_add` only raises it. What the owner can
change meanwhile (a plan closed, a cap lowered, a cost raised) is checked again at step 3: then the certificate is
issued and the user is not made, as for any other refusal of the store there, and the answer is `partial`, with no
units taken. The certificate is left for the owner to revoke; the next migration makes it a user no agent owns.

**A certificate signed, and the issue still failing.** `act_client_create` answers `failed` and deletes the client's
record when `engine_issue` fails. Signing is not the last thing `engine_issue` does, so a failure may come after the CA
has signed. A sale therefore reads the CA database for the new client after a failed issue: a certificate it lists as
valid makes the answer `partial` (`what` `profile`: "the certificate is signed, and its user was not made"), never
`failed`, and no units are taken. Only an issue after which the database lists no certificate for it is `failed`.

**A process stopped between taking units and answering.** The `taken` entry is written before the user, and marked
`pending` in the same write, so a stop in between leaves units taken for a user that is not written. Every write of the
credit store, under the users' lock, first looks at the pending entry: when its user is not there, or has a lower
version than the entry names, what it paid for never landed, and a `reversed` entry gives the units back before
anything else is done; when its user is written, the mark is dropped. Only the pending entry is ever repaired: the lock
lets one charge run at a time, and the next write repairs what a stopped one left. An entry a restore brought back from
a backup is never pending here, whatever its place in the ledger: its user may come later in the same restore, or stay
at this server's version, and it was paid for there. A user file that cannot be read is damage, not a missing user: the
work stops, and nothing is reversed. The stopped request's ID stays `pending` in the frame
(`docs/design/machine-api.md`), so a retry is `request_pending` and never runs it again; the caller reads the balance
and the users, and sends a new ID.

**A request ID sent again.** A sale or an add-on that took units ends `ok` or `partial`, never `failed` (B5-02): what
went wrong after the units were taken is a part left undone, and the frame keeps the response, so a retry of its ID
gets it and takes nothing. A request that ended `failed` took nothing and made nothing, and its ID is given back.

### The order ID of `sales`

`agents.credit_add` by `sales` must carry a `request_id`, which is the order ID of the payment, and it is kept in the
entry for ever, not only for the frame's 24 hours. A second `credit_add` with an order ID the ledger holds adds nothing:
with the same agent and units it answers the entry already there, `ok`; with others it is `conflict`. A restore merges
entries by ID and keeps every order ID either side has, so a payment is credited once also after a restart or a restore.
An owner's `credit_add` carries no order.

### A restore

The ledger is the member `darban/credit` of the backup's closed list (G11), with its own size cap (16 MiB), read by
`users.ParseCredit` (strict, every entry checked, an order ID or an entry ID twice refused, a reversal of no taken
entry refused), and `stores.credit` in the manifest. A check refuses an archive whose credit does not read, or whose version is not the one this version writes.

A restore merges, under the users' lock, as it does the users: every entry this server has stays, and one only the backup
has comes back, by ID, after this server's; this server's `pending` mark stays, and the backup's is not taken; for each agent, the settings with the higher `version` win, this server's on a tie; a cost this
server has stays, and one only the backup has comes back. So balances, derived from the entries, are what both sides
add up to; an order credited on either side stays credited. The file it replaced is kept with the rest of what the
restore replaced, and put back by a rollback. A backup without credit leaves this server's as it is. The merge is
`darban-core users credit-merge --backup FILE`; run again after a stop, it changes nothing more.

### The order of the locks

CA lock, then the users' lock, then nothing: the credit store is written under the users' lock and takes no other
lock under it. The check of `internal/identity` runs under the users' lock, before anything is read, as for every
verb of `internal/users`; it reads the directory without taking the identity lock, as it does today. A restore takes the
users' lock inside the CA lock, as it does for the users. The verbs of credit that only read take the users' lock too,
for as long as one read, so a stopped sale is repaired before any balance is shown; `plans.list` and `plans.get` read
the costs without it.

### Data format

The credit store is new, so `DARBAN_DATA_FORMAT` (`lib/common.sh`) goes from 2 to 3: a version that does not know it
would leave it behind on a restore. One Go table names the version of each store (`identity` 1, `users` 1, `credit` 1)
and the data format they make together (`internal/backup`, `formats.go`); a test fails when a store's version
changes without that table, and when `lib/common.sh` says another data format (B5-07).

## The verbs

| Verb | Who | What it changes | How it ends |
| --- | --- | --- | --- |
| `agents.credit_get` | owner, operator; agent their own; root | nothing | `ok`; `not_found` for a person who is not an agent, or another agent |
| `agents.credit_ledger` | owner, operator; agent their own; root | nothing | `ok`, a page, latest first; `not_found` as above |
| `agents.credit_add` | owner, `sales` (Telegram, with its order ID); root | one `added` entry | `ok`; `ok` with the same entry for an order ID used before; `conflict`, `not_found`, `invalid` (units 1 to 1,000,000) |
| `agents.set_cap` | owner; root | the agent's cap, or none | `ok`; `not_found`, `invalid` (0 to 100,000) |
| `agents.set_plans` | owner; root | the plans opened for the agent | `ok`; `not_found`, `invalid` (a plan that is not there, or has no cost) |
| `users.create` | owner, operator; `sales` for a buyer; agent their own, from a plan opened for them | a user, a certificate, and for an agent one `taken` entry | `ok`; `partial` when the certificate is signed and the user was not made, or the profile file was not written; `failed` only when nothing was signed and nothing taken; `insufficient_credit`, `agent_cap_reached`, `not_found` (a plan not opened), `invalid` |
| `users.addon` | owner, operator; `sales` for a buyer; agent their own, with an add-on opened for them; root over SSH | the user's volume, days and profiles, and for an agent one `taken` entry | `ok`; `partial` when certificates were issued, or one signed, and the add-on was not put on the user (nothing taken), or the balance could not be read after it; `insufficient_credit`, `not_found` (another's user, an add-on not opened), `invalid` (no limit to add to, not an add-on), `conflict` (`if_version`) |
| `plans.list`, `plans.get` | as today; an agent sees the plans opened for them, with their cost | nothing | `ok` |
| `plans.create`, `plans.update` | owner, operator, as today | the plan, and its cost | `ok`; `invalid` |

The credit verbs answer for agents only: a person who is not an agent, or not there, is `not_found`. A disabled agent
keeps their balance and ledger, which the owner still reads; they can do nothing, as any disabled person.

`users.addon` on a user with no volume limit, or no time limit, has nothing to add to, as `AddVolume` and `AddDays` say
today: it is `invalid`, and nothing is taken. Its volume and days go on the user's as they are under the users' lock.
An add-on that gives profiles issues them as `profiles.add` does, under the CA lock, one certificate each, for a user
who is active: `darban user addon` (`act_user_addon`) holds the CA lock from `addon-check`, which also gives the names
the profiles get (the next of P1, P2...), through every certificate, to `addon`, which puts the whole add-on on the
user in one write: for an agent the `taken` entry first, marked pending, then the index and the user. A certificate
that could not be issued, or an `addon` the store then refuses, leaves the certificates issued so far, and the add-on
not put on the user: `partial` (`what` `addon`), nothing taken; they are the owner's to revoke. A full cap does not
refuse an add-on: it makes no new user.

For G10: `users.Store.RenewCharge(decision, user, plan)` is the one function a renewal calls, under the users' lock,
after it read the user and before it changes them; its `Commit(user)` then writes the entry and the user, in the
order the repair needs. For an agent it makes the same checks and the same entry as a sale; for anyone else it takes
nothing. It is built and tested with the credit; G10's `users.renew` calls it when it lands.

`plans.list` and `plans.get` are answered by the machine interface with the credit, so an agent sees what they may
sell. `plans.create`, `plans.update` and `plans.remove` are not answered there yet: root sets a cost over SSH.

## Merging several servers

Written now, for a future main server; nothing merges yet. Entries merge by ID, so the same entry is never counted
twice; an order ID on two entries is the same payment, and the older entry wins. Credit stays on person IDs, so it
follows the person through a merge of directories.
