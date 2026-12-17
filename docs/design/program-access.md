# Programs, their keys and what each may do (G24)

A web panel, a bot and a shop are separate programs ([the boundary of the core](core-boundary.md)). Each uses the core
through the machine interface with a key of its own. This document says what a program is, what the core lets it do, and
what is left when one of them is taken over. The frame around every request is in [machine-api.md](machine-api.md). The code
is `internal/programs` (the store and the keys), `internal/identity` (the table and the check) and `internal/api` (the
admission).

No program exists until the owner makes one (H7). Issue [#134](https://github.com/MohZeh/Darban-VPN/issues/134) comes in
four parts, and this is the first: who a program is. Later parts add a cap on its users, the socket's units and an SSH account
installed by the core, the menu, and the backup of `programs.json`.

## What a program has

| Field | Meaning |
| --- | --- |
| `id` | 128 random bits, as 32 hexadecimal digits. It is never used again, also after the program is removed. |
| `name` | By the rules of a person's name. No two programs have the same one, in any letter case. |
| `kind` | `service` or `console`. It never changes. |
| `scopes` | One or more of `read`, `manage`, `settings`, `network` and `admin`. |
| `reach` | Of a service only: `own`, the users it made, or `all`. |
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
| `own` | Both reaches. With `own`, only what the service made. | `hello`, `whoami`, `plans.list`, `plans.get`, `users.*`, `profiles.*`, `shares.*`, `sessions.list`, `sessions.end`, `events.since`, `usage.user` |
| `whole` | Only the reach `all`. | `status`, `jobs.*`, `settings.*`, `cert.get`, `dns.*`, `geo.refresh`, `plans.create`, `plans.update`, `plans.remove`, `audit.*`, `backup.now`, `backup.list`, `update.*`, `crl.fix`, `usage.server`, `overview.*` |
| none | Never. | `auth.*`, `account.*`, `persons.*`, `programs.*`, `groups.*`, `backup.set_key`, `backup.download`, `backup.download_part`, `restore.*` |

With the reach `own`:

- A user belongs to the service that made it, with its profiles, links, connections, events and usage.
- Any other object is `not_found`, as one that does not exist, and no list shows it (H5).
- A user a person or root made is the server's own, and so is one whose program was removed. No service with the reach `own`
  finds it, also a later one with the same name.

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
sudo /usr/local/lib/darban/darban-core programs add --name "Shop" --kind service --scopes read,manage --reach own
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
  With `all`: the same for every user, and the server's settings and updates when the scopes allow them.
- **What they cannot do.** Try a password: they are refused before the attempts, so they cannot get an address banned or
  an account slowed down either. Manage persons, programs or the backup key, or take a backup or restore one. With `own`,
  read or change a user of another.
- **What they can still learn.** Whether a name is taken. Names are the server's, so `users.create` with the name of any
  valid certificate is `conflict`. Nothing else of that user is told.
- **What the owner does.** `programs.disable` at once, then a look at `audit.list` filtered by that program. Suspend the users
  it should not have made. After the service is clean, `programs.new_key` and `programs.enable`.
- **What to do before.** Give a service the fewest scopes, and the reach `own`.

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
