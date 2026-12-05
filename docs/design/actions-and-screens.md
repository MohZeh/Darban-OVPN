# Actions and screens

The manager in Bash (`bin/darban` and `lib/darban`) keeps what it does apart from what it asks:

- An **action**, an `act_` function, never asks anything and never reads the terminal. It takes its answers as
  arguments, writes its results as records on file descriptor 3, and returns a status from the table below. It may
  print messages for the person, as `info`, `ok`, `warn` and `fail` do.
- A **screen**, an `scr_` function, asks, then calls actions. It turns their status into what the menu did before.
- An action reaches OpenVPN only through the `engine_*` functions of `lib/darban/engine.sh`.

`scripts/check-modules.py` checks the first rule over the whole call graph of the manager: no `act_` function reaches
a prompt of `lib/ui.sh` (`ask`, `prompt_valid`, `confirm_line`, `confirm_choice`, `choose_one`, `pause`), a `read`
whose input is neither redirected nor piped, `select`, or `/dev/tty`, however many calls deep. A function called by a
name held in a variable is not followed, so an action does not call one that way. `--self-test` plants such calls,
two deep among them, and fails unless each is caught. CI runs both in its Lint job.

## Records

A record is one line: its kind, then its fields, separated by a tab, as `darban-core` writes its own
(`internal/records`). A field is never empty and never holds a tab, a line break or NUL; `record` in
`lib/darban/core.sh` writes `-` for an empty field and refuses the others. No field of these actions needs a line
break, so the records stay one a line. Text that does hold line breaks, as the lines of the client table, is written
escaped for `printf %b`: a backslash as `\\` and a line break as `\n`.

`darban-core json` reads records on standard input and writes them as one JSON array, an object a record: `kind`, then
the fields by their names. `internal/records/json.go` holds the kinds and their field names. A field marked there as
one where `-` means none becomes `null`. A record of a kind it does not know, with another number of fields, with an
empty field or with text that is not UTF-8 fails the whole call, and nothing is written. A kind only ever gains fields
at its end.

## Status

| Status | Name | Meaning |
|---|---|---|
| 0 | | Done. |
| 1 | | Not done; the action said why. |
| 40 | `ACT_INVALID` | An argument is not valid. Nothing changed. |
| 41 | `ACT_CONFLICT` | What the action acts on changed since it was read, as another session can. Nothing changed. |
| 42 | `ACT_NOT_FOUND` | What it acts on is not there any more. |
| 43 | `ACT_PARTIAL` | The main step is done; a later one is not, and the action said what is left. |
| 44 | `ACT_UNAVAILABLE` | This server cannot do it. |

A number never changes and is never reused. `run_action` reports 40 to 44 as 1, as the menu and the commands did
before there were actions.

## Calling an action

- An action whose failure ends the screen is called as any command: errexit stops the screen, with the action's own
  status, which `run_action` reports as 1.
- `capture_records <variable> <act_ function> [argument]...` runs an action in the same shell and puts its records in
  the variable. It returns the action's status, so the screen can tell 43 from 1.
- An action that only reads, as `act_client_table` and `act_sessions`, can be called in a command substitution with
  its records on standard output and its messages on the terminal: `{ data=$(act_x 3>&1 1>&4); } 4>&1`.

## What is split

Every screen but the setup of a server, uninstalling this tool, and Remove everything:

- The clients and their links: the list (`scr_list`, `act_client_table`), creating (`act_client_create`), revoking
  (`act_client_revoke`, `act_session_end`), sharing (`act_profile_write`), links and files (`act_files_sweep`,
  `act_shares_list`, `act_link_cancel`, `act_file_delete`) and who is connected (`act_sessions`).
- Settings: the server address (`act_set_domain`), the OpenVPN protocol and ports (`act_set_listeners`,
  `act_port_share_on`, `act_port_share_off`), how long shares last (`act_set_link_hours`), the link port
  (`act_set_link_port`) and the link certificate (`act_link_cert_set`).
- Advanced: routing (`act_set_routing`), DNS for clients (`act_set_client_dns`), the VPN network
  (`act_set_vpn_network`), ciphers, keepalive and log detail (`act_set_ciphers`, `act_set_keepalive`,
  `act_set_verb`), client lifetime (`act_set_client_days`), download access (`act_set_download_access`) and TCP MSS
  (`act_set_tcp_mss`).
- Blocked destinations: countries (`act_set_countries`), their sites (`act_set_country_mode`), the owner's own
  addresses (`act_block_address`, `act_unblock_address`) and the lists (`act_update_lists`).
- DNS on this server: on and off (`act_dns_server_on`, `act_dns_server_off`), the upstream (`act_set_dns_upstream`),
  its switches (`act_dns_toggle`), the name lists (`act_set_name_lists`, `act_update_name_lists`) and the owner's own
  names (`act_own_name`).
- Maintenance: Diagnostics (`act_health`), the repair of the blocklist (`act_repair_crl`), restarting OpenVPN
  (`act_restart_openvpn`) and a backup (`act_install_age`, `act_backup_now`). A backup locked with a passphrase is
  made by its screen: age asks for the passphrase on the terminal.
- Restore (`act_restore_apply`, `act_restore_resume`, `act_restore_rollback`, `act_restore_acknowledge`) and update
  (`act_update_install`, `act_restore_previous`, `act_toggle_update_notice`).

Each screen keeps its place in the module of what it changes, beside its actions; the menus are in
`lib/darban/screens`. An action takes what its screen asked, so it checks it again and says the same words when a
value is not valid; from the menu that never happens, since the screen checked it first.

`darban-core index --view table` lays out the client table of `darban list` and of `c` in menu 2 in one call, with the check
of the CA key that `darban list` needs: whether `private/ca.key` is the key of `ca.crt`. It answers only when it can
tell for sure; for an encrypted key, or one of a kind it does not read, openssl tells, with the words it always had.
The rows come with their sort fields, and Bash sorts them in its locale, as before. `tests/run-tests.sh` compares the
table with the one Bash laid out before (`tests/fixtures/list-clients-before.txt`), in a UTF-8 locale and in the C
locale.
