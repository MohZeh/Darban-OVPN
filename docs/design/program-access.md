# Programs, their keys and what each may do (G24)

A web panel, a bot and a shop are separate programs ([the boundary of the core](core-boundary.md)). Each uses the core
through the machine interface with a key of its own. This document says what a program is, what the core lets it do, and
what is left when one of them is taken over. The frame around every request is in [machine-api.md](machine-api.md). The code
is `internal/programs` (the store and the keys), `internal/identity` (the table and the check) and `internal/api` (the
admission).

No program exists until the owner makes one (H7). Issue [#134](https://github.com/MohZeh/Darban-VPN/issues/134) comes in
four parts. The first says who a program is; the second says which users are its own, how many it may have, and how a request
acts once. Later parts add the socket's units and an SSH account installed by the core, the menu, and the backup of
`programs.json`.

## What a program has

| Field | Meaning |
| --- | --- |
| `id` | 128 random bits, as 32 hexadecimal digits. It is never used again, also after the program is removed. |
| `name` | By the rules of a person's name. No two programs have the same one, in any letter case. |
| `kind` | `service` or `console`. It never changes. |
| `scopes` | One or more of `read`, `manage`, `settings`, `network` and `admin`. |
| `reach` | Of a service only: `own`, the users that belong to it, or `all`. |
| `max_users` | Of a service only: the most active users it may have, up to 1,000,000. 0, or left out, is no cap. |
| `disabled` | Its key is refused while this is true. |
| `created` | When it was made. |

The store is `/var/lib/darban/programs.json`, root's only (0600), read strictly and written whole (H2, H6), under its own
lock. A server holds at most 100 programs. A file that is there and cannot be read refuses every program, and nothing
replaces it with an empty one; root's own way in goes on working.

## The two kinds

- **A service acts for itself.** A shop makes the user a customer paid for; a bot reads how much is left. Nobody signs in. Its
  scopes, its reach and the marks of the table are all it may do.
- **A console does nothing for itself.** The owner, operators and viewers sign in through it, and each acts by their own
  role. Its scopes are a ceiling: through a console without `admin`, not even the owner manages persons. It must have
  `read`, because the verbs of signing in need it.

**Why two.** The wrong attempts of a sign-in are counted for the address of the person who types. Only the program sees
that address, so the core has to take the program's word for it. If a shop could also sign persons in, a shop that was taken
over could try the owner's password from a new made-up address each time, and no ban would ever stop it. So only a console
may touch a password, and a service is refused before the core looks up any person or hashes anything.

## The key

`drbp_` and 32 random bytes in base64url, 48 letters in all. The prefix tells a person, or a tool that scans for secrets, what
the text is.

- It is shown once, by `programs.add` or `programs.new_key`. The core keeps only its SHA-256. A slow hash is for passwords:
  nobody guesses 256 random bits, and a slow one would let a stranger keep the core busy.
- The hashes of all programs are compared, each in constant time.
- A new key makes the old one useless at once.
- It is sent in the body of every request over the socket, as `"program": {"key": "..."}`. It is never an argument of a
  command, and it is in no file, audit entry, log, answer or example. A text in an answer or in the audit that looks like a
  key is cut there, wherever the caller put it.

## The admission

For each request over the socket, after the strict parse and the lookup of the verb:

1. **The program, from its key.** No key, a wrong one, an old one, and that of a disabled or removed program get one answer,
   `program_refused`. These requests share one small bucket, so guessing is slow and never holds up a program that has its key.
2. **What its kind allows.** A service that sends a `session`, a `recheck`, `auth.login` or `auth.setup` gets
   `program_not_allowed`. So does a console that sends no session with any other verb.
3. **The scope.** The verb's scope is one of the program's scopes, or it is `program_not_allowed`.
4. **The rate.** A service has one bucket of its own. A console has one for each address, and then each person has theirs.
5. **The one check** of `internal/identity`: for a person, their role; for a service, the mark of the verb and its reach.

The one check reads the programs again. The commands of `darban` that act for a program (`--caller program:ID`) pass through
it too, under their own lock, so a service that was disabled a moment ago makes no user.

## The marks: what a service may do

A row of the table (`internal/identity/policy.go`) without a mark is never open to a service. So a verb added later is closed
until someone decides, and a test lists every verb with its mark.

| Mark | Which services | Verbs |
| --- | --- | --- |
| `own` | Both reaches. With `own`, only what belongs to the service. | `hello`, `whoami`, `plans.list`, `plans.get`, `users.*`, `profiles.*`, `shares.*`, `sessions.list`, `sessions.end`, `events.since`, `usage.user` |
| `whole` | Only the reach `all`. | `status`, `jobs.*`, `settings.*`, `cert.get`, `dns.*`, `geo.refresh`, `plans.create`, `plans.update`, `plans.remove`, `audit.*`, `backup.now`, `backup.list`, `update.*`, `crl.fix`, `usage.server`, `overview.*` |
| none | Never. | `auth.*`, `account.*`, `persons.*`, `programs.*`, `groups.*`, `users.assign`, `backup.set_key`, `backup.download`, `backup.download_part`, `restore.*` |

With the reach `own`:

- A user belongs to the service that made it, or that the owner gave it to, with its profiles, links, connections, events and
  usage.
- Any other object is `not_found`, as one that does not exist, and no list shows it (H5).
- A user a person or root made is the server's own, and so is one whose program was removed. No service with the reach `own`
  finds it, also a later one with the same name.

## Whose each user is

The user's file holds the ID of its service in `program`. Nothing there means the server's own: a user a person or root made.

- **The owner sees it.** Every answer with a user has `program`. It is left out for the server's own, and for a user whose
  program was removed. `users.list` takes `program`, an ID, and finds the users of that one, also of a program that was
  removed. A service with the reach `own` gains nothing by the filter: the ID of another finds nothing.
- **When `programs.json` cannot be read**, nobody can tell whether a program is still there. Every program is refused then,
  so no person gets in either. Root still does, and sees the ID as the user's file has it. It is never left out then, because
  that would say the user is the server's own.
- **`users.assign`** gives one user to a service or, with no program, to the server. It is the owner's, with the scope `admin`,
  and no service may ask it. A program that is not there is `not_found`, and a console is `invalid`. It ends no session and
  changes no profile, and the cap of the service does not hold it up.
- **After a program was removed**, its users stay and go on connecting. Root finds them and gives them away on the server:

```sh
core=/usr/local/lib/darban/darban-core
at="--dir /var/lib/darban/users --identity /var/lib/darban/identity.json"
sudo $core users list $at --program OLD_PROGRAM_ID
sudo $core users assign $at --id USER_ID --program PROGRAM_ID
```

  A line `program USER PROGRAM` follows the line of each user that has one.

## The cap

`max_users` is compared with the service's active users. A user is active while one of their profiles is neither revoked nor
removed and their days have not ended, suspended or not.

- **What it binds.** Whatever the service asks for that makes one more user active: `users.create`, `profiles.add`,
  `users.add_days`, `users.set_duration`, `users.set_start` and `users.addon`. Past the cap it is `user_limit_reached`. One
  place in the store decides, for every verb: it looks at whether the user counted before the change and counts after it.
- **What it does not bind.** A change that leaves the number the same or lower, also above a cap that was lowered. The owner,
  operators and root. A service with the reach `all` that changes a user of another: its own number does not grow.
- **When.** Under the CA lock before a certificate is issued, and again under the users' lock when the user is written. So a
  refused request leaves no certificate, and two at once do not both take the last place.
- **Lowering it cuts nobody off.** The users stay, and the service makes no new one until it is below.
- **A user's file that cannot be read** may be one of the service's. A change that needs the number is `unavailable` then, and
  does not say which file it is.
- **Who sees it.** The service sees its `max_users` and `active_users` in `whoami`, and the owner sees both in `programs.get`.
  `active_users` is left out when it cannot be told.
- `programs.set_access` sets the cap together with the scopes and the reach. Left out there, it means no cap.

## A request that acts once: `reference`

A program asks for a user, and the connection is lost before the answer. It cannot know whether the user was made. With a
`reference`, a text of its own, it just asks again: a day or a month later, the core makes no second user.

`users.create`, `users.add_days`, `users.add_volume` and `users.addon` take one: 1 to 64 letters, digits and `. _ : -`, and
nothing that looks like a program's key.

| Asked again with the same reference | Answer |
| --- | --- |
| The same verb and the same params | `ok`, with the user as they are now. Nothing is changed and no certificate is issued. |
| Other params, or another verb | `reference_used`. Nothing is changed. |
| A `users.create` whose user the caller no longer reaches | `reference_used`, and nothing is told of the user. No second one is made. |

- **Where it is kept.** In the user's own file, in the same write as the change, with the verb, the program that asked, a
  SHA-256 digest of the params and the time. So there is never one without the other, and a backup holds both.
- **What is compared.** The params without `reference` and `if_version`. The reference is looked for before `if_version`, the
  cap and the limits of the verb, because the change it names may be what moved them.
- **Where it is looked for.** For `users.create`, in all users. For the others, only in the user the request names.
- **Whose it is.** The program's that asked, also after `users.assign`. Two programs may use the same text. Persons and root
  share the server's own.
- **How long.** Each user keeps the last 1,000. The oldest then goes, and a request that names that one acts again.
- **Not a `request_id`.** That one gives back the same answer for 24 hours, for any verb. A request may carry both. One whose
  `request_id` is `request_pending`, because the core stopped, is sent again with a new `request_id` and the same `reference`.
- **Not shown.** No verb lists references. The core does not know what the text stands for, so put nothing private in it.

### When the core stops in the middle

`users.create` issues the certificate first and writes the user after it.

- **Before the certificate is signed:** nothing was made. The retry makes the user.
- **After the user is written:** the retry is answered with that user. If the request asked for more profiles and the stop came
  between them, the user has fewer; add the rest with `profiles.add`.
- **Between the two:** there is a valid certificate that belongs to no user yet. The retry is `conflict`, because the name is
  in use, and it stays so: no second user and no second certificate are made. The owner has two ways out:
  - Revoke the certificate, from menu 4. That frees the name, and the next retry makes the user.
  - Open the menu. It makes a user of every certificate that has none. This one is the server's own, with no limits and no
    reference, so the owner sets its limits and gives it to the service with `users.assign`. The service then finds it in
    `users.list`; the retry itself stays `conflict`.

  An add-on that gives profiles is the same: a stop in between leaves a certificate that is no user's, nothing of the add-on is
  on the user, and the retry is `conflict` until that certificate is revoked. Then it puts the whole add-on on.

## Sessions belong to a console

`sessions.json` keeps, with each session, the ID of the console it was opened through and a stamp of the key the console had.

- A token used through another console is `session_expired`, and the session is not touched.
- Disabling or removing a console, or giving it a new key, ends the sessions opened through it. Each use compares the stamp
  too, so a change that stopped half way leaves no session that works.
- Enabling a console again brings no session back.

## Managing programs

The verbs `programs.list`, `get`, `add`, `set_access`, `new_key`, `disable`, `enable` and `remove` are the owner's, with the
scope `admin`. `add`, `set_access`, `new_key` and `remove` need the password again. Root has them all on the server:

```sh
sudo /usr/local/lib/darban/darban-core programs add --name "Web panel" --kind console --scopes read,manage,settings,network,admin
sudo /usr/local/lib/darban/darban-core programs add --name "Shop" --kind service --scopes read,manage --reach own --max-users 500
sudo /usr/local/lib/darban/darban-core programs list
```

The key is printed once, after the line of the program.

Removing a program cuts off no user. A change that is saved while the sessions could not be ended says so: `partial` with the
part `session` through the interface, exit status 1 from the command. A new key is given even then.

An owner can disable or remove the console they are using. Root enables it again, or makes another, over SSH.

## Threat model

What an attacker gains, and what still limits them.

### A service is taken over

The attacker has its key, and so everything the service may do.

- **What they can do.** With the reach `own`: read, change, suspend and make users of that service, and take their profiles.
  With `all`: the same for every user, and the server's settings and updates when the scopes allow them. A `max_users` limits
  how many users they can make.
- **What they cannot do.** Try a password: they are refused before the attempts, so they cannot get an address banned or
  an account slowed down either. Manage persons, programs or the backup key, or take a backup or restore one. With `own`,
  read or change a user of another.
- **What they can still learn.** Whether a name is taken. Names are the server's, so `users.create` with the name of any
  valid certificate is `conflict`. Nothing else of that user is told.
- **What the owner does.** `programs.disable` at once, then a look at `audit.list` filtered by that program. Suspend the users
  it should not have made. After the service is clean, `programs.new_key` and `programs.enable`.
- **What to do before.** Give a service the fewest scopes, the reach `own`, and a `max_users`.

### A console is taken over

This is the worse case, and the core cannot make it harmless. A console sees every password and code typed into it, and tells
the core the address of each person.

- **What they can do.** Act as any person who signs in while they hold it, within that person's role and the console's scopes.
  Keep a password typed there and use it again. Try passwords from made-up addresses, which the ban of an address does not stop.
- **What still limits them.** The wait after each wrong attempt at an account, up to 30 seconds, whatever the address. TOTP:
  each code works once, and a stolen password alone opens no session. The password again, with a code, for persons,
  programs and the backup key. The scopes of the console, which its persons cannot raise above. A session that works only
  through that console, and ends after 30 minutes without use or 12 hours in all. The audit, which the interface cannot change.
- **What the owner does.** Over SSH, not through the console: disable it, which ends every session opened through it. Then set
  new passwords with `darban persons reset-password`, reset TOTP, and look at the persons and the programs for any that should
  not be there.
- **What to do before.** Use TOTP. Leave `admin` out of a console that does not need it.

### A key is stolen

A key alone does nothing from another machine: it must reach the socket on the server. Someone who can is the program, until
`programs.new_key`. The old key stops working at once, and the sessions of a console with it.

### A process of the group `darban-api` without a key

Being of the group opens the socket and nothing more. Every request without a right key is `program_refused`, from one small
bucket they all share. It can tell that the core is there, and fill that bucket; a program with its key is not slowed by it.

### Root

Root can read and change everything here, and the core does not defend against it.
