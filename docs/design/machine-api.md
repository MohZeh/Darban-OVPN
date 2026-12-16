# The machine interface: the frame (G8b)

`darban-core api` is how the web panel, the bot and root's own scripts ask Darban for something: one JSON request in,
one JSON response out. The types, the verbs and the error codes are the contract in `api/v1` (G8a). This document is
the frame around them (G8b, `internal/api`): the ways in, the one admission every request goes through, the request
IDs, the rate limits, the audit, and the rule of a result. The verbs themselves, beyond the frame's own, come with G8c.

## Ways in and channels

The channel of a request follows from the way it came in, which the process knows from the system. The body never
names it, and a body whose parts do not fit its way in is `bad_request`.

| Way in | How | Channel | Who asks |
| --- | --- | --- | --- |
| sudo | `darban-core api`, run as root | `root` | root; the body sends no session, actor or recheck |
| socket | one connection of `darban-api.socket`, from a process of the group `darban-api` or root | `panel` | the person of the session the panel sends |
| bot | SSH as `darban-bot`, whose key runs only `darban-core api --bot`, through sudo | `telegram` | the actor the bot names, within the channel's ceiling |

### The panel's socket

The socket is activated by systemd, one process per connection, so a request never shares a process with another and
nothing is kept in memory between them:

```ini
# darban-api.socket
[Socket]
ListenStream=/run/darban/api.sock
SocketUser=root
SocketGroup=darban-api
SocketMode=0660
Accept=yes

# darban-api@.service
[Service]
ExecStart=/usr/local/lib/darban/darban-core api --socket
StandardInput=socket
StandardOutput=socket
StandardError=journal
```

The core reads the peer's uid from the socket (`SO_PEERCRED`, which the peer cannot choose) and serves it only when it
is root or of the group `darban-api`. The panel writes one request, closes its side for writing, and reads one
response. When the socket does not answer, the panel shows `core_unavailable` (DRB-CORE-501); the core never raises
that code. These units are installed with the web panel.

### The bot's SSH command (SSH-02)

- A system account, `darban-bot`, with its password locked and no shell of its own to offer: `sshd` runs the forced
  command whatever the client asks. G24 installs it, and tests the SSH side: no shell, no PTY, no `-L`, `-R` or `-D`.
- Its one key, in `~darban-bot/.ssh/authorized_keys`, is the line `BotKeyLine` makes:
  `restrict,command="sudo -n /usr/local/lib/darban/darban-core api --bot" <key> darban-bot`. `restrict` closes the
  PTY, every forwarding, the agent and X11. A key with options or a comment of its own is refused.
- `/etc/sudoers.d/darban-bot` lets the account run exactly that command, and keeps `SSH_ORIGINAL_COMMAND`, so the core
  sees it:

  ```text
  Defaults:darban-bot env_keep += "SSH_ORIGINAL_COMMAND"
  darban-bot ALL=(root) NOPASSWD: /usr/local/lib/darban/darban-core api --bot
  ```

- `darban-core api --bot` takes no other argument; runs only as root, started by sudo for `darban-bot` (`SUDO_UID`);
  refuses, without reading anything, a non-empty `SSH_ORIGINAL_COMMAND` (a command the client asked for); and reads the
  request from stdin alone. The account cannot use plain `darban-core api` to reach root's channel.
- The channel is the account and the key. The `actor` a request names (a Telegram account, or the service `sales`) acts
  only within the channel's ceiling, and with its own role. A Telegram account no person holds may do nothing.
- Turning the channel off in the SSH menu closes it (`darban-core api access --channel telegram --open no`) and removes
  the key (G24).

## Scopes and ceilings

Every verb of the table (`internal/identity/policy.go`) needs one of five scopes: `read`, `manage`, `settings`,
`network`, `admin`. Each channel but root's has a ceiling, the scopes it may use, kept in `/var/lib/darban/api/access.json`:

- the panel: open, with every scope;
- the bot: closed until root opens it, then `read`, `manage` and `settings`; `network` and `admin` only when root opens
  them from the SSH menu.

Only root writes the file (`darban-core api access`); no verb of the interface does, so the interface never changes
its own access. A file that is there but cannot be read closes every channel but root's (H6). Root's channel has no
ceiling: the table's `root` flag decides which verbs it reaches.

## The admission

Every request goes through these steps, in this order, before any handler runs. Each refusal is one code of
`api/v1/errors.go`, and no handler is reached any other way.

| Step | What | Refused with |
| --- | --- | --- |
| 1 | The way in gives the channel. | (the process is refused before any request is read) |
| 2 | The body is parsed strictly (H2): one JSON document, no unknown key, no key twice, no two keys that differ only in case, valid UTF-8, at most 1 MiB; its parts fit the way in. | `bad_request` |
| 3 | The verb is one of the table. | `unknown_verb` |
| 4 | The channel is open, and the verb's scope is within its ceiling. | `channel_not_allowed` |
| 5 | The caller's rate limit: the panel's address, or the bot's actor. | `quota_exhausted` |
| 6 | The verb's params are parsed strictly, then checked. | `bad_request`, `invalid` |
| 7 | Who asks: the panel's session (`internal/auth`), with the password again when the request sends it; the bot's actor; or root. | `session_expired`, `address_banned`, `bad_credentials`, `code_required`, `slow_down`, `role_forbidden` |
| 8 | The one check of `internal/identity` (H3): the person as the directory holds them now, their role on this channel, the password again, and how far they reach. | `role_forbidden`, `never_from_telegram`, `reauth_required`, `not_available` |
| 9 | The person's rate limit, by role. | `quota_exhausted` |
| 10 | The request ID. | `request_id_used`, `request_pending` |
| 11 | The handler; what it did becomes `ok`, `partial` or `failed`. | the handler's |
| 12 | The audit entry. | (none: a failure to write it is told on stderr, and the response stays what the verb did) |

`auth.login` and `auth.setup` come before any session: on the panel they skip steps 7 to 9, and `internal/auth` runs
the same check of step 8 itself, for the person they name, under the attempts of the address.

### The password again

The six verbs marked `recheck` in the table (`account.password`, `account.totp_enroll`, `account.totp_disable`,
`persons.add`, `persons.remove`, `backup.set_key`) pass step 8 on the panel only with `Request.Rechecked`. Only
`internal/auth` sets it, after it checked the password, and the current code when the person's TOTP is on, sent in the
request's `recheck`. No JSON sets it: the field has no JSON name, and a body that names it is refused as an unknown key.
A `recheck` sent with any other verb is `bad_request`, so the core never hashes a password for nothing. Through
Telegram these verbs are `never_from_telegram`, whatever the ceiling.

### Costly work after admission (B4-10)

Nothing costly runs before step 5. The password is first hashed in step 7, inside the attempts guard of
`internal/auth` (a banned address or a slowed account is refused before it), and `auth.setup` hashes the new password
only after its one-time code is found. Before step 5 the frame only reads the small `access.json`. The cost of one
hash is measured by `BenchmarkPasswordHash` (`internal/identity`), to be read before G34 opens the panel to the
internet.

## Request IDs

A request may carry a `request_id` (1 to 64 letters, digits and `. _ : -`; for `sales`, the order ID). A retry with the
same ID acts once.

- **Scope.** An ID is the caller's own: the channel and the actor (root, a person, the service `sales`, or, before a
  session, the panel's address). Two callers may use the same ID.
- **Store.** `/var/lib/darban/api/requests.json`, root's only, read strictly and written whole (H6). Each request is
  kept by an HMAC-SHA256 of its caller and its ID, with an HMAC of its verb and its params, and its response. The key
  of the HMACs is `requests.key` beside it, 32 random bytes made on first use.
- **No secret.** Neither the session token nor the password sent again is part of the digest; every value of a key
  named `password`, `new_password`, `code`, `token` or `secret` in the params, in any letter case, is taken out before
  the digest. The response of a verb whose result is shown only once (`auth.login`, `auth.setup`,
  `account.totp_enroll`, `shares.create`, `profiles.download`, `backup.download`, `backup.download_part`) is not
  kept: a retry of one is `request_id_used`. A part of a backup is asked for again without an ID, or with a new one.
- **States.** A first request is kept as `pending`, then runs. What is kept when it ends follows from its response:

  | How it ended | What is kept | A retry |
  | --- | --- | --- |
  | `failed` | nothing: nothing was changed (the result rule), so the ID is given back | runs |
  | `ok`, or `partial` | the response | gets it, and does not run |
  | `ok` or `partial` of a verb whose result is shown once | that it ended | `request_id_used` |
  | `partial` with the part `outcome`: whether it acted is not known | `pending`, with the time it ended | `request_pending` without `until`, at once |
  | it did not: its process was stopped, or its response could not be kept | `pending` | `request_pending`, as below |

  The same ID with another digest is `request_id_used`.
- **Running.** A retry while the first is `pending` is `request_pending`, with `until`. A request runs for seconds:
  anything longer is a job. So one still `pending` after `PendingLife` (10 minutes) stopped without an answer. Whether
  it acted is not known, so it is never run again under that ID: a retry is `request_pending` without `until`, and
  the caller looks at the state and sends a new ID.
- **Life.** An ID is kept 24 hours after its request began (`RequestLife`), whatever its state.
- **Two caps**, both kept when the file is written, so a file the core wrote is always one it reads again:
  - **20,000 IDs.** When they are full, the oldest that ended go first. A `pending` one is never dropped to make room:
    whether it acted is not known, and a retry would run it again. With only pending ones left, a new request with a
    `request_id` is `unavailable`, before anything runs, until the oldest is 24 hours old.
  - **32 MiB.** When the responses take more, those of the oldest requests are taken out, and their IDs stay as ended: a
    retry of one is `request_id_used`, and does not run. A response larger than the whole file is given to the caller
    and kept the same way.
- **Lock.** `requests.json.lock`, held for one read and one write, never while a verb runs: a request running is the
  state `pending`, not a held lock. See the order of the locks below.

## Rate limits

`/var/lib/darban/api/rate.json` holds one bucket of tokens per caller and per person, kept by a hash of who it is.
Root has none.

| Bucket | Size | Fills at |
| --- | --- | --- |
| a caller: the panel's address, or the bot's actor | 60 | 2 a second |
| an owner or an operator | 120 | 4 a second |
| a viewer | 60 | 2 a second |
| an agent, or the service `sales` | 60 | 1 a second |
| a buyer | 20 | 1 every 5 seconds |

A refusal is `quota_exhausted`, with `until`. A bucket unused for an hour is full again, and is dropped.

## The audit

Every request leaves one entry in `/var/lib/darban/api/audit.jsonl`, refused ones included: the time, the way in
(`caller`), the channel, the person and their role at that time when known, the verb (`-` when the request was not
read), the target, the status and code, and the request ID. Never a token, a link, a password or the params. Each
entry is one line, appended under `audit.jsonl.lock` and synced. A line a stopped process left cut short is cut off by
the next entry. Past 4 MiB the file becomes `audit.1.jsonl`, replacing the one before.

`audit.list` (owners and operators, scope `admin`) shows the entries, the latest first, filtered by person, verb, code,
channel and time, one page of at most 200. It shows the addresses banned now, read-only, through the read hook
`Service.Bans`: today the bans of the panel's sign-in (`internal/auth`); G34 adds those its firewall holds. Nothing of
the interface sets or lifts a ban. `audit.get` shows one entry by its ID.

## The result rule (N30-13)

1. **Success means exit 0.** A response is `ok` only when everything was done, and only `ok` exits 0. `failed` means
   nothing was changed; `partial` exits 3. So after an effect nothing is `failed`, whatever goes wrong then.
2. **A half-done result has its own record kind.** A command of darban that did something and not everything exits 3
   and writes, for each thing left undone, a record of the kind `partial` (`what`, `id`, `detail`) of
   `internal/records`, which reads records all or nothing. The response is `partial`, never `ok`, with each in
   `partial`.
3. **Every `act_` without a screen checks all its preconditions again under the lock.** An effect that cannot be undone
   (a certificate issued or revoked, a session ended) is checked again at its commit: the state that allows it is read
   after the last wait, under the lock the effect happens in, and never taken from the admission. `profiles.revoke` and
   `profiles.add` read the certificate, the user and their state under the CA lock; `sessions.end`, which has no lock
   over OpenVPN, reads the connections and who holds the profile just before it ends one. The caller's reach is the
   admission's, and no verb changes who owns a user today: one that does must take the CA lock, and the commands above
   must then be given the owner to check under it.
4. **No "current state" is taken from the caller.** No field of a request carries the state of the server as the
   caller sees it; the core reads it under its lock every time.

The frame enforces the first two: a handler's error is `failed`; a handler that did something and then failed returns
what it left undone, and the response is `partial`; a result that is not of the verb's type, or cannot be written, is
`internal` for a verb that only reads, and `partial` for any other; every response passes `v1.Response.Validate` before
it is written. `FromResult` turns a command's result document (`internal/clijson`) into the same three: exit 0 is `ok`;
exit 3 with `partial` records is `partial`; exit 1 is `failed`, with the code of its reason. The last two are each
verb's, and G8c's handlers follow them.

### An effect that is not known, or not shown

The contract has no status of its own for these. They are `partial`, with a part (`what`) of the frame:

| `what` | When | `result` |
| --- | --- | --- |
| `outcome` | Whether the verb acted, or how far, is not known: its command was started, and was killed, wrote no result document, or one that contradicts itself (exit 3 without a `partial` record too); or OpenVPN was asked to end a session and did not answer. | what the state shows now, or only the ID the caller sent |
| `result` | The verb acted, and its result could not be read or built: the user, the settings, the link's address, the job's ID, or the deadline of a plan. | only what is known, such as the user's ID |
| `session` | A profile is revoked, and a connection it has open could not be ended (`profiles.revoke`); or a password is set, and no session was opened (`auth.setup`). | the verb's |

A caller never sends the same thing again after `outcome`: it looks at the state first. A command that changed nothing
is kept apart, and is `failed`: one that could not be started, or that refused its command line (exit 2). A command that
found a server it cannot manage says so in its document (`unavailable`). `settings.plan` changes nothing of the server,
so one without a whole answer is `failed`, and so is every verb that only reads.

A link that could not be made is `failed`, though its profile file was written again on the server first: no link and no
certificate came of it, and a retry writes the same file again.

## Jobs and restarts

The frame keeps nothing of a job in memory: `jobs.get` and `jobs.list` read the job's files each time. A restart of
`darban-api.socket`, or of one of its processes, changes nothing of a job: a job still running is read as running,
and one whose process is gone as `interrupted`, never `done` (`TestAJobIsReadTheSameAfterTheInterfaceRestarts`).

systemd stops every process of a connection's service when the connection ends. So a verb that starts a job (G17,
G18) starts it outside the service, in a unit of its own (`systemd-run --unit=darban-job-<ID> --collect ...`), never
as a child of the request's process. The job is for who the check accepted, under the install the request was admitted
with (`job start --actor`, `--gen`, `docs/design/jobs.md`): no field of a request says either.

## The order of the locks

The frame's locks are in the one order of `docs/design/jobs.md`, at its end: `access.json.lock`, `rate.json.lock`,
`requests.json.lock`, `downloads.json.lock`, `/run/darban-restore/upload.json.lock` and `audit.jsonl.lock`, and the panel's `sessions.json.lock`. Each is held
for one read and one write of its own file, with no other lock taken under it, and never while a verb runs; that of the
downloads is taken by their two verbs, and let go before a byte of a backup is read for a part. The admission takes them one
after another, never together; the attempts lock of the sign-in and the identity lock it takes inside it are
`internal/auth`'s, also taken alone.

## What G8c adds

The verbs: the node layer and its fake engine, the single path to OpenVPN's management interface and its TCP warning,
`sessions.*`, `shares.*`, `events.since`, `profiles.revoke`, the free-seat count in `status`, and the handlers of the
verbs the table already has. Until then a verb without a handler here is `not_available`, after the whole admission.

- **The node layer** (`internal/node`). Every action that touches OpenVPN goes through a `Node`: today only the local
  one, `local`, whose engine is `openvpn`. Each session it gives carries `node` and `engine`. Its shared parts (who
  may see a session, the order, ending one, the free addresses) are tested against a fake engine.
- **One path to the management interface.** The engine asks OpenVPN through `internal/mgmt`, one connection at a time
  under its lock. When `server.conf` puts the interface on a TCP port of localhost instead of a unix socket,
  Diagnostics warn: any local user can send it commands.
- **H4.** `internal/users.Store.Servable` is the one rule: a profile whose user is suspended or not active is
  `not_servable`, and one whose user's days have ended is `user_expired`. `shares.create`, `profiles.add`, the share
  link and the rebuilt profile of the SSH menu all ask it before they hand a profile out. The link service cannot read
  the users store, so the sweep, which runs as root every five minutes, removes the links and kept profiles of a user
  who may no longer have them. A certificate no user holds is the CA's to decide.
- **H9.** A session shows the client's real address. No decision depends on it.
- **The result rule.** `profiles.revoke` runs the whole revocation of the SSH menu (`darban profile revoke`): the CA,
  the CRL, the session and the links. When the CRL is not published after the CA revoked the certificate, the result
  is `partial` with the part `crl`, never `failed` (B4-05). When a connection of the profile could not be ended, it is
  `partial` with the part `session`: the command writes the record `open_session` and exits 0, as the menu and the
  command line always did, and only the interface makes it a part left undone. `profiles.add` is strict: a user who is not active gets
  no profile. A verb whose target was read by the caller earlier checks it again under the lock: `sessions.end` reads
  the connections again before it ends one, and a session that is gone, or no longer the caller's, is `not_found`.
- **Jobs.** No verb of G8c starts a job. A later verb that does starts it outside the service of the connection, as
  `docs/design/jobs.md` says, and answers with the job's ID.

## What G17 adds

Every setting through the interface, checked by one schema (`internal/settings`) that the menu uses too:
`load_config` hands the settings file to `darban-core config check --file -`, and the `act_set_*` checks call
`darban-core config check --key K --value V`. When `darban-core` cannot judge the file, its settings are not used and
nothing is written over it. `settings.get` reads the files as the menu reads them; `settings.set` changes group 2
(`darban settings set KEY=VALUE...`) and refuses every key of group 3, which changes only through a plan
(`docs/design/plan-apply-confirm.md`). `dns.lists` gives the downloaded lists and the server's own, and `dns.refresh`,
`geo.refresh` and `cert.get` start a job (`docs/design/jobs.md`). `cert.get` gets this tool's Let's Encrypt certificate,
which `link_cert=letsencrypt` then takes; its scope and roles are those of `settings.plan` and `settings.apply`, which
change the certificate of the link page. The endpoint list of G4 is read only, and `server_address`
carries a hint when it is an IP address: a DNS name lets the server move without new profiles. One setting is not read
from a file: `link_cert`, where the certificate of the link page comes from. `settings.get` asks `darban settings certs`
once, which runs the menu's checks and no network request, and gives each source with whether it can be chosen now and,
when not, the reason in a word. When that command does not answer, the other settings are given all the same. The
interface neither takes nor gives the path of a certificate or a key. Each group has a test
that gives the same files through the menu and through the interface.

## What G18 adds, part 1

The backups and the blocklist. Both ways, the menu and the interface, run the same `act_` functions.

- **`backup.list`** reads the manifests in the folder of the backups, never an archive, so it answers on a server whose CA
  is broken too. A backup's ID is made of the name of its archive; the name, which holds the server's, is not given.
- **`backup.download`** takes that ID and nothing else: no path or address comes in, and none goes out (H1). The file must
  be a regular one in that folder that begins as an age file, and its SHA-256 that of its manifest; the private key of age
  is never on the server, so what leaves is always locked. The answer is a download ID, its size and its checksum.
- **`backup.download_part`** gives up to 512 KiB of it from `offset`, in base64, so an answer stays within the 1 MiB of a
  request. Until the 10 minutes of the ID are over, any part may be read again, the last one too: a lost answer costs one
  part. The ID is of the person who got it; for anybody else it is `not_found`. The file is pinned when the ID is
  given, by its name, size and time: one the pruning removed is `not_found`, and one that was replaced is `conflict`,
  never parts of two files. The panel checks the whole file against `sha256` at the end. The rate limits are the usual ones:
  on `quota_exhausted` the panel waits until `until` and goes on from the same offset.
- **`/var/lib/darban/api/downloads.json`** holds the open downloads, at most four of one person (a new one ends their
  oldest) and 64 in all: a hash of each ID, never the ID, with whose it is and until when. It is read strictly, and one that
  is damaged is refused and left as it is (H6). A part is kept in no store: not here, not in `requests.json`, not in the
  audit.
- **`backup.set_key`** is the one verb here that needs the password again. The core checks the whole key, its checksum
  included, before anything runs, so a wrong letter is found now and not by the next backup. A private key is refused, and
  is in no answer, audit entry or command line. `darban backup set-key` then writes `backup.conf`: the key, when it was
  set, and who set it, as `root` or `person:ID`, never a name. Diagnostics say so, with a warning for a week when the key
  replaced another. No backup is made by it: the next automatic one is, though nothing else changed, since the newest opens
  only with the old key (its manifest keeps the fingerprint of the key it is locked with). The panel offers `backup.now`
  after it.
- **`backup.now`** starts the job `backup.now`. It starts none, and answers `unavailable`, when it could only fail.
- **`crl.fix`** runs `darban crl fix`, the repair of the menu without its question about restarting OpenVPN: a connection
  that could not be ended is a part left undone (`session`), and links that are still there are `links`.
- **A restore that stopped half way.** The menu and the command line finish it before they do anything else. The
  interface does not: finishing may stop OpenVPN for minutes, and whether to finish or to undo it is the owner's to say.
  The core runs `darban` with `DARBAN_CALLER=api` in its environment, and every command that would have finished it is then
  `unavailable` and changes nothing.
- **Why a command changed nothing.** A command may add a record `why` with one word, which ends the `detail` of the answer:
  `restore_unfinished`, `no_key` (no backup key is set) or `no_age` (the package age is not installed).

## What G18 adds, part 2: the restore

The owner opens a backup on their own computer (the private key of age never reaches the server) and uploads the tar; the
core checks it, says what it would put back, and restores it as a job. What a restore checks and how it changes the server
is the code of `darban restore`; the interface adds only the way in.

- **`restore.upload_part`** takes the tar in parts of at most 512 KiB, in base64, since a request is at most 1 MiB. The
  parts come in order: a part starts where the one before it ended, and any other is a `conflict` whose `detail` says where
  the next one starts. The last part sent again with the same bytes is accepted and changes nothing, so a lost answer costs
  one part. A tar is at most 32 MiB. A tar of 253 valid clients is about 2 MB and one of 1,000 about 8 MB; one of 1,000 valid
  and 9,000 revoked clients is about 25 MB (estimates from the sizes of the files, each rounded up to the blocks of a tar).
  A larger one is restored over SSH, with `darban restore`.
- **Where it is.** An opened backup holds the CA key in the clear, so the upload is kept in memory: `/run/darban-restore`, a
  folder of root's (0700, its files 0600). Before the first part the core checks that the whole fits there with 8 MiB to
  spare, and answers `unavailable` when it does not. There is one upload on the whole server, and it is the person's who
  began it: a new one of theirs takes its place, and for anybody else it is `busy`, with `until`. It is deleted 15 minutes
  after the last part, an hour after `restore.upload`, when its restore ends however it ended, and by a reboot;
  `darban sweep` deletes what is past its time. On the disk its files are only while something checks or restores it:
  `restore.preview`, and `restore.run` before it starts the job, open it for some moments in `/var/lib/darban/.drill.*`, a
  folder of root's (0700) that is removed when the check ends, however it ends (one that was killed leaves it, and
  `darban sweep` deletes it after an hour); and the restore itself lays the files out beside their places. Its bytes are
  never in the kept requests, the audit, the log or a refusal. A backup that is still locked is refused at its first part.
- **`restore.upload`** ends the upload: the size and the SHA-256 of the whole must be those of the owner's file. It gives the
  ID the restore is asked for with. No verb takes a path, an address or a file name (H1).
- **`restore.preview`** runs `darban backup preview`, the restore drill and the comparison with this server, in a temporary
  folder that is removed. The owner types the fingerprint of the CA, from outside the backup. `clashes` are the profiles
  that a user here and another in the backup both hold. `unverified` says that this server cannot know what was revoked or
  issued after the backup.
- **`restore.run`** asks for the preview again, and starts the job only when there is no clash (`profile_clash`) and, for an
  unverified restore, `accept_unverified` is true. The job checks everything once more, under the CA lock, and decides.
  A backup that would be refused says why in one word, the last of `detail`: `other_ca` (not the CA that was named),
  `bad_backup` (its files do not pass), `older_than_ca` (certificates were issued or revoked after it), `users_unread`,
  `not_set_up` (the server is not one of this tool's setup), `upload_gone` or `restore_unfinished`.
- **A restore signs everybody out**, the owner too: the job goes on, and `jobs.get` reads it after signing in again. A
  program that is reached over the VPN cannot be reached while OpenVPN is off, which a restore takes minutes for.
- **`restore.resume` and `restore.rollback`** are the jobs that finish or undo a restore that stopped half way. They take the
  ID that **`status.restore`** gives, also of one begun over SSH, and end no other: `no_such_restore`, or `conflict`
  when another began meanwhile. Its `state` says what may end it: `open` (either), `committed` (only `restore.resume`,
  which cleans up) or `undoing` (only `restore.rollback`). `status`, `jobs.*`, `backup.list`, `update.list`, `update.run` and these two
  verbs answer while a restore is unfinished.

## What G18 adds, part 3: the updates

An update comes from the official release and no other place: a request names a version, never an address, a file or a
command (H1). The installer, its checksums and the way back are those of the menu.

- **`update.list`** runs `darban update list`, which gives the answer the last check kept, with its time (`checked`). It asks
  GitHub again only when the menu would: an hour after a check that worked, ten minutes after one that failed or as long
  as GitHub asked for, one check at a time. A request that finds a check due waits for it, usually less than a second and
  up to about 40 seconds when GitHub does not answer. `offered` holds the newest release when it is newer than `current`,
  with `raises_data_format` from its file `DATA-FORMAT` and `published`, the time that file was published (0 when it is not
  known). `state` says what the check found, so that a server without internet is not taken for one that is up to date:

  | `state` | What it means |
  |---|---|
  | `new` | `offered` has a release. It stays so when a later check fails: `checked` says from when it is |
  | `current` | the installed version is the latest |
  | `limited`, `offline`, `bad` | the last check failed: GitHub asked this server to wait, did not answer, or gave no version |
  | `off` | the setting `update_check` is `no`, so this server does not look for releases |
  | `unknown` | it has not looked yet |

  `previous` is the version the latest update replaced, or null. `possible` is false, with the code `data_format_newer`, when
  that version cannot read the data this server keeps now.
- **`update.run`** starts the job `update.run --offered VERSION`, only for the version `update.list` offers: any other is
  `not_found` (`not_offered`). The job asks the official release again before it installs: when another version is offered
  by then it fails as `conflict`, when none is as `not_found`, when GitHub does not answer as `unavailable`, and nothing was
  changed. An unfinished restore does not stop it: the installer finishes it, as in an update from the menu.
- **`update.rollback`** starts the job `update.rollback`, *Restore previous version* of the menu without its questions. It is
  refused before a job is made, with one word at the end of `detail`: `not_found` (`no_previous`), `data_format_newer`
  (`previous_version`), `conflict` (`change_waiting`: a change of settings waits for its confirmation) or `unavailable`
  (`restore_unfinished`: an older version may not know the journal). The job judges all of it again.
- The job ends by the darban-core that is installed then, and `jobs.get` reads it afterwards: every request is a new
  process. One that was interrupted says to start it again, or to run the installer over SSH.
- These verbs need nothing of the CA or of OpenVPN, so they answer on a server whose CA is broken.
