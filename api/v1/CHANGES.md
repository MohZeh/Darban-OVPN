# Changes to the contract

Until `v1.1.0`, every change to something that already exists in `api/v1` is written here: the date, what changed,
why, and that the panel agreed. Additions are written here too. After `v1.1.0` the contract only grows (README.md).

## 2026-12-06

- The first contract (G8a, #147): the frame, the types of the 96 verbs of the policy table, the table of error
  codes, and the examples.
- `shares.list` and `shares.end` (#148) are verbs, next to `shares.create`.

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
