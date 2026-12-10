# Changes to the contract

Until `v1.1.0`, every change to something that already exists in `api/v1` is written here: the date, what changed,
why, and that the panel agreed. Additions are written here too. After `v1.1.0` the contract only grows (README.md).

## 2026-12-06

- The first contract (G8a, #147): the frame, the types of the 96 verbs of the policy table, the table of error
  codes, and the examples.
- `shares.list` and `shares.end` (#148) are verbs, next to `shares.create`.
- G8b (#112), the frame of `darban-core api`: two codes are added, `request_id_used` (DRB-CORE-206) and
  `request_pending` (DRB-CORE-207), for a `request_id` used again (docs/design/machine-api.md). `channel_not_allowed`
  (DRB-AUTH-302) and `quota_exhausted` (DRB-LIM-301) are raised now; `core_unavailable` (DRB-CORE-501) is the web
  panel's to raise when the socket does not answer. `bad_request` (DRB-CORE-101) also covers a request whose parts do
  not fit the way it came in (a session sent by the bot, an actor sent by the panel, a password again with a verb
  that does not need it, a command of the SSH client). `Response.Until` is also set by `request_pending`. No code,
  name or type changed. These are additions; the panel's agreement is asked in the pull request.
- G8c (#148), the verbs: one code is added, `not_servable` (DRB-USER-206), for a profile no route hands out because
  its user is suspended or the profile is not active (H4); `user_expired` (DRB-USER-201) is raised now, by
  `internal/users.ErrEnded`, for a user whose days have ended. `engine_busy`, `engine_unreachable` and
  `engine_timeout` are raised now by the verbs that ask OpenVPN, and `profile_in_use` and `no_store` by the verbs of
  the users store. The ID of a share in `shares.list` and `shares.end` is the link's 64-hex key; a share made before
  G8c has no transport of its own and shows the server's. `events.since` gives `next`, the last sequence number it
  examined, so the next call starts after it even when no event of that page was the caller's. Every session, event
  and usage record carries `node` (`local`) and `engine` (`openvpn`). A revoke whose CRL was not published is
  `partial`, never `failed` (B4-05). No code, name or type changed. These are additions; the panel's agreement is
  asked in the pull request.

## 2026-12-07

- G15 (#122), the jobs: a fifth state, `interrupted`, is added to the job states (`JobInterrupted`). A job that was
  queued or running when the server restarted, or whose process ended without saying how, is read as `interrupted`,
  never as `done`. A reader that knew four states sees a value it did not know, so a panel treats any state but
  `queued` and `running` as the end of the job. No field of `Job` changed. The row `busy` (DRB-CORE-201) is raised
  now, by `internal/jobs.ErrBusy`; its code and meaning are the same. This is an addition; the panel's agreement is asked in the pull request.
- G16 (#123), plan, apply and confirm: `plan_stale` (DRB-NET-202) and `confirm_expired` (DRB-NET-203) are raised
  now, by `darban settings apply` and `darban settings confirm`, and `port_in_use` (DRB-NET-201) by a plan of a port
  another program holds; their codes and meanings are the same, only their "reserved" notes changed. `SettingsPlan`'s
  `sessions_cut` is the number of clients connected now; the core gives no number when OpenVPN's management interface
  cannot say, and G8b reads that as unknown. No type changed.
- G17 (#124), every setting through the machine interface: `settings.get`, `settings.set` (group 2), `settings.plan`,
  `settings.apply`, `settings.confirm`, `settings.pending`, `dns.lists`, `dns.refresh` and `geo.refresh` have
  handlers. One schema in `internal/settings` checks a setting for the menu and for the interface alike. `Setting`
  gains `hint`, set on `server_address` when it holds an IP address, since a DNS name lets the server move without
  new profiles. `SettingsPlan`'s `sessions_cut` is now nullable (`*int`): null when OpenVPN cannot say how many
  clients are connected. A plan's `where` may now be `config` (the settings file) or `domain` (the server address)
  as well as `server.conf` and `nat`; its new keys are `udp_port`, `tcp_port`, `protocol`, `link_port`, `tcp_mss`,
  `server_address` and `restart`. `plan_stale`, `confirm_expired` and `port_in_use` are raised now through the
  interface; their codes and meanings are the same. `dns.lists` gives each list's `kind`, `downloaded` or `own`.
  `dns.refresh` refreshes every list that is on and refuses a request that names lists (`invalid`). No code is added
  or reused. The keys of the examples changed to match the schema. These are additions, except `sessions_cut`, whose
  type widens; the panel's agreement is asked in the pull request.

## 2026-12-10

- The outcome of a request after it acted (follow-up to #112 and #148). Nothing that changed the server, or may have, is
  `failed` any more: it is `partial`, with one of three new values of `what`. `outcome`: whether the request was done is
  not known, because the command it ran stopped without an answer; look at the state before asking again. `result`: it
  was done, and its result could not be read, so `result` holds only what is known (a `User` with its `id` alone, an
  empty `Settings`, a `Share` without `url`, a `JobRef` without `job`, an `Applied` with `deadline` 0). `session`: the
  profile is revoked and a connection of it may still be open (`profiles.revoke`), or the password is set and no session
  was opened (`auth.setup`, with an empty `token`). These answers were `internal`, or, for an open connection, `ok`.
- The `request_id` of a request that ended with `outcome` answers `request_pending` without `until`. `request_id_used`
  also covers a request whose response is not kept any more, and `unavailable` a server with too many requests whose end
  is not known. No code, name or type changed, and no status is added. The panel's agreement is asked in the pull
  request.
