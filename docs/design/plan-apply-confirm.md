# Plan, apply, and confirm or roll back a change of settings

A change of the server's settings can leave OpenVPN running and still cut the owner off: a provider's firewall that
blocks the new port, a network the owner's own clients cannot route. The menu rolls a change back only when OpenVPN does
not come back. G16 (#123) adds the other half: a change made through `darban settings` stays only when a person says it
works, within 120 seconds; without that word it is rolled back, whatever happens meanwhile to the panel, the VPN, the
SSH session or the server itself. The code is `lib/darban/change.sh`; the verbs `settings.plan`, `settings.apply`,
`settings.confirm` and `settings.pending` of api/v1 are wired to it in G8b.

## The commands

| Command | Does | Result records | Fails with |
|---|---|---|---|
| `darban settings plan KEY=VALUE... [--json]` | reads the files, prepares the new ones, keeps the plan | `plan`, then one `change` per line of the difference | `invalid`, `conflict` (a change is waiting), `unavailable` |
| `darban settings apply PLAN [--json]` | puts the plan in place and arms the rollback | `applied` (the plan, the deadline) | `not_found`, `plan_stale`, `conflict`, `unavailable`; partial |
| `darban settings confirm PLAN [--json]` | keeps the change | `confirmed` | `not_found`, `confirm_expired`, `conflict` (the change is not complete); partial |
| `darban settings pending [--json]` | the change that waits, and the seconds left | `waiting`, then its `change` lines; nothing when none waits | |
| `darban settings rollback [PLAN] [--boot] [--json]` | puts the old settings back now | `rolled_back` | partial |

`rollback` is what the timer and the boot unit run; root may run it too, to give up a change before its time.

The keys of G16 are those whose change is only a change of `server.conf` and of the NAT file, followed by a restart:
`port` (a server that listens on one protocol), `routing` (`full` or `split`), `client_dns`, `vpn_network`,
`data_ciphers`, `keepalive` and `verb`. Each is checked as its menu screen checks it, and prepared by the same code
(`conf_set_directive`, `conf_listeners_file`, the NAT lines of `act_set_vpn_network`).

G17 adds `udp_port` and `tcp_port` (one listener each), `protocol` (`udp`, `tcp` or `both`; a listener that is added
gets a free port, and the protocol is refused while `port-share` is on), `link_port` and `tcp_mss` (written to the
plan's copy of the settings file, `config`, by `config_write`, as the menu writes it; `tcp_mss` also regenerates the
NAT file), `server_address` (the address file `/etc/darban/domain`, `domain`; the profiles are resent), and
`restart=yes`, a plan that only restarts OpenVPN. `port-share` and the link certificate are not plan keys: both act on
services (the link page, certbot) and not only on files, so the rollback of a plan could not undo them. They stay in
the menu.

A plan lists every line that changes: where (`server.conf`, `nat`, `config` or `domain`), the field, the old value and the new one. This tool
never edits the host's firewall (`host_firewall_check`), so no plan has a `firewall` line; the menu warns about a port the
firewall may block, as before. The effects are `sessions_cut`, the clients connected now, all of whom the restart
disconnects (`-`, null, when OpenVPN's management interface cannot say), and `resend_profiles`, true for `port` and
`data_ciphers`, which the profiles carry.

## The files

All in `/var/lib/darban/settings` (`CHANGE_DIR`), mode 0700, written by root only.

- `plans/<ID>/`: a plan, the ID 32 hexadecimal digits. `plan` holds its ID, when it was made, when it expires (10 minutes
  later) and its effects; `reads` holds the SHA-256 of every file the plan read (`server.conf`, the NAT file, the settings
  file `/etc/darban/config`, the address file `/etc/darban/domain`), or `absent`; `changes` holds the lines of the
  difference; `files/` holds the new `server.conf`, NAT file (`nat`), settings file (`config`) and address file
  (`domain`), only those that change. An expired plan is removed by the next plan and is `not_found`.
- `pending/`: the change that waits for its confirmation. `record` holds the plan's ID, when it was applied, its deadline
  (applied + 120 seconds) and who applied it; `changes` its lines; `old/` the files as they were before, `new/` the files
  that were put. It is made as `pending.new/`, every file synced, and renamed to `pending/` in one rename, before the first
  effect of the apply. While it is there, nothing else changes `server.conf`, the NAT file, the settings file or the
  address file (below).
- `pending/complete`: the mark that every step of the apply worked, down to OpenVPN listening again. It is written last,
  after the files are synced, whole and renamed, and removed as the first step of a rollback. Only a change that has it
  can be confirmed. A record without it, one written by a version before the mark among them, is a change that is not
  complete.
- `outcomes`: the final result of the last 20 changes, one line each: the plan's ID, `confirmed` or `rolled_back`, and
  the time, with `incomplete` after it when a confirm rolled the change back for lack of the mark. It is written in full
  to a temporary file, synced and renamed.

## The states

```
plan ──apply──► pending ──every step worked──► pending, complete ──confirm (before the deadline)──► confirmed
                   │                              │
                   ├──timer (at the deadline), boot unit, rollback, late confirm──┴──► rolled back
                   │
                   ├──confirm of a change that is not complete──► rolled back
                   │
                   └──a rollback that does not finish──► pending, not complete, reported partial; tried again
```

1. **Apply**, under the CA lock. The plan must exist and not be expired, else `not_found`. No change may be pending
   (`conflict`). Each file the plan read is read again and hashed: one hash that differs is `plan_stale`, and nothing
   changes. The pending record is written and renamed into place; then the transient timer
   `darban-settings-rollback-<ID>.timer` is armed with `systemd-run --on-active=120 --on-unit-inactive=30`; only then are
   the files put in place, the NAT file loaded, OpenVPN restarted and its listeners waited for. When the timer cannot be
   armed, the pending record is removed, nothing was changed, and the apply fails `unavailable`. With DNS on this server
   and a new VPN network, Unbound moves too. Last, `pending/complete` is written, and only then does the apply say the
   change is applied. When any of these steps does not work (OpenVPN does not come back on the new files, Unbound cannot
   move, the mark cannot be written), the apply rolls the change back at once, under the lock it holds, and fails:
   "nothing was changed", or partial when the rollback did not finish.
2. **Confirm**, under the CA lock. When the pending change is the plan named and its deadline has not passed, `confirmed`
   is written to `outcomes`, the pending record is removed and the timer stopped. When the deadline has passed, the
   confirm rolls the change back itself, under the same lock, and answers `confirm_expired`. When the change has no
   `pending/complete`, the apply died half way (it held this lock until its end, so it cannot be still running), or a
   rollback did: the confirm rolls the change back at once and answers `conflict`, not `confirm_expired`, since the
   person was in time. A second confirm answers the same, from the `incomplete` of the outcome. When the plan was already
   rolled back for another reason (`outcomes`), it answers `confirm_expired`; when it was already confirmed, it answers ok
   again. `darban settings pending`, which takes no lock, says in its text when the waiting change is not complete.
3. **Rollback**, under the CA lock, the same with and without the mark, which it removes first. Each file of `old/` is put back by a rename, the NAT file loaded, OpenVPN restarted
   and its listeners waited for, and Unbound moved back when the VPN network changed. Only when every step worked is
   `rolled_back` written to `outcomes`, the record removed, the timer stopped, and the rollback recorded in the system
   journal (`journalctl -t darban`, which `audit.list` reads). A step that fails keeps the pending record, says which step
   failed, and ends as partial (`ACT_PARTIAL`, with a `partial` record): it never says the old settings are back. The
   timer runs the rollback again 30 seconds later, until it finishes.

**Exactly one final result.** Confirm and rollback take the same lock, the CA lock, and each decides from the pending
record and `outcomes` as they are once the lock is held: the first to hold it writes the outcome, and the other finds it.
The outcome is written before the pending record is removed, so a crash between the two leaves a record whose outcome is
known: the next rollback or boot finds `confirmed` and only removes the record, never rolling a confirmed change back.

**Confirmation is a person's act.** Only `darban settings confirm`, which a person runs, or the panel sends for a person
who pressed the button (G8b), writes `confirmed`. Nothing in this tool confirms by itself: not OpenVPN coming back, not a
check of health, not the boot. A test reads `lib/darban/change.sh` and finds the confirm called by no other function.

## The boot unit

The transient timer does not outlive a reboot. `darban-settings-boot.service` (oneshot, `WantedBy=multi-user.target`,
`ConditionPathExists=/var/lib/darban/settings/pending`) runs `darban settings rollback --boot` at each boot when a change
is pending, before OpenVPN starts: whatever its deadline, a change that was not confirmed before the reboot is rolled back.
When the rollback does not finish, the unit arms the same transient timer, which tries again every 30 seconds.

At boot the rollback only puts the old files back (and loads the NAT file, which replaces its own table whole, so a second
load by `darban-nat.service` is harmless). It restarts nothing and waits for no listener: the unit is ordered before
`openvpn-server@server.service`, `darban-nat.service` and `unbound.service`, whose start jobs wait for it, so a blocking
`systemctl restart` there would wait for a job that waits for it, until the unit's timeout killed it with the record still
there. Those services start after it with the old files; Unbound's file is written, checked and renamed without starting
Unbound. A service that is somehow running already is only queued to restart (`--no-block`), and so is the timer that
tries again.

## What else is refused while a change waits

A rollback puts back whole files: `server.conf`, the NAT file, the settings file and the address file. So while
`pending/` exists, every other writer of any of them refuses with `conflict` (`change_held`, `ACT_CONFLICT`) and says a
change waits for its confirmation, before it loads a rule, restarts a service or writes a file. Each asks under the CA
lock, since a change can begin to wait while it waits for that lock; one that downloads or installs something first asks
before that too.

| Writer | Writes | While a change waits |
|---|---|---|
| `darban settings set`, `settings.set` | the settings file | refused once, before the first key: nothing changes, never partial |
| Download access, client days, link hours, link port, update notice | the settings file | refused |
| Countries, their sites, own addresses (`blocked_commit`) | NAT, the settings file | refused |
| DNS on this server, its upstream and its switches | `server.conf`, NAT, the settings file | refused |
| Name lists and own names (`names_commit`) | the settings file | refused |
| TCP MSS (`mss_apply`) | NAT, the settings file | refused |
| Server address (`act_set_domain`) | the address file | refused |
| The settings of the menu that restart OpenVPN (`new_conf_file`, `conf_apply`), port sharing | `server.conf` | refused |
| A restore of the CA (`act_restore_apply`) | all of them | refused |
| Update the lists, as a job or from the menu | NAT, the settings file | refused |
| The daily update of the lists (`geo_daily`) | NAT, the settings file | skipped with a line saying so, exit 0; the next daily run updates them |
| The first link ever (`choose_link_port`) | the link port, in the settings file | refused; a link whose port is saved writes nothing and works |
| The five-minute sweep, the link service, connection events | none of them | run as always |

`save_config` refuses too, for a writer that did not ask. The apply and the rollback do not pass through it: they copy
whole files.

Restore previous version refuses as well (`change_held_version`), before it asks and again under the CA lock: an older
version may have no `darban settings`, and then neither the timer nor the boot unit could roll the change back. The menu
itself shows the plan of a change before it asks, and applies it as before: the person who answers is at the terminal.

## The locks

G16 adds no lock. Plan, apply, confirm and rollback take the CA lock (`ca_lock`, number 4 in `docs/design/jobs.md`),
and nothing else; the pending record is the mark of an unfinished change, as the journal is of a restore. A restore that
is unfinished keeps the CA lock refused (`darban_lock`), so no change is applied and no rollback runs until it is finished;
the timer tries again. The CA lock is never held while a person is asked.

## Errors

| Case | Reason | Code |
|---|---|---|
| A key or a value that is not valid, or a plan with nothing to change | `invalid` | DRB-CORE-103 |
| The port of a plan is held by another program | `port_in_use` | DRB-NET-201 |
| The plan is not there, or expired | `not_found` | DRB-NET-204 |
| A file the plan read has changed | `plan_stale` | DRB-NET-202 |
| A change is already waiting (another plan, another writer), or the value clashes with a route or a setting | `conflict` | DRB-CORE-202 |
| Confirm of a change that is not complete | `conflict` | DRB-CORE-202 |
| Confirm after the deadline, or after the rollback | `confirm_expired` | DRB-NET-203 |
| OpenVPN not active, the files not in a form the plan knows, or the timer cannot be armed | `unavailable` | DRB-CORE-203 |
| A rollback that did not finish | partial, exit 3 | |

`darban settings` exits 0 when done, 1 when it failed and nothing was changed, 2 for a mistake in the command, and 3 when
a rollback did not finish. With `--json` the reason is in the result document (`internal/clijson`).
