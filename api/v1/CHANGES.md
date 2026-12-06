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
