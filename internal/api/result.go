package api

import (
	"fmt"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
	"github.com/MohZeh/Darban-OVPN/internal/clijson"
	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/jobs"
)

// The result rule (N30-13), which every verb of G8c follows when it runs a command of darban:
//
//   - success is exit 0, and only that: the response is ok;
//   - a command that did something and not everything exits 3 and writes, for each thing left undone, a record of
//     the kind "partial" (internal/records, which reads records all or nothing): the response is partial, never ok,
//     with each of them in Partial;
//   - any other exit is failed, and means nothing was changed: its reason gives the code.
//
// The two other parts of the rule are the handlers': every act_ without a screen checks all its preconditions again
// under the lock, and no "current state" is taken from the caller (no field of a request carries one).

// partialKind is the record of a part left undone, of internal/records. Its fields are those of v1.Partial
// (TestThePartialRecordIsTheFrames).
const partialKind = "partial"

// reasons are the reasons of a failed command, as the errors the frame answers.
var reasons = map[string]error{
	"invalid":     identity.ErrInvalid,
	"conflict":    ErrConflict,
	"not_found":   ErrNotFound,
	"unavailable": ErrUnavailable,
	"busy":        jobs.ErrBusy,
	// darban settings (G16).
	"plan_stale":      ErrPlanStale,
	"confirm_expired": ErrConfirmExpired,
	"port_in_use":     ErrPortInUse,
}

// FromResult is what a command of darban did, as a handler returns it: its partial records for a command that exited
// 3, nothing for one that exited 0, and the error of its reason for any other. A document whose status and exit do not
// agree, or a partial without a record that says what was left, is a fault of the core, never a success.
func FromResult(doc clijson.ResultDoc) ([]v1.Partial, error) {
	switch {
	case doc.Status == "ok" && doc.Exit == clijson.ExitOK:
		return nil, nil
	case doc.Status == "partial" && doc.Exit == clijson.ExitPartial:
		var out []v1.Partial
		for _, r := range doc.Records {
			if r.Kind != partialKind {
				continue
			}
			what, id, detail := r.Fields["what"], r.Fields["id"], r.Fields["detail"]
			if what == nil || id == nil || detail == nil {
				return nil, fmt.Errorf("%w: a partial record without its fields", ErrInternal)
			}
			out = append(out, v1.Partial{What: *what, ID: *id, Detail: *detail})
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("%w: %s stopped half way without saying what it left undone", ErrInternal, doc.Command)
		}
		return out, nil
	case doc.Status == "failed" && doc.Exit != clijson.ExitOK && doc.Exit != clijson.ExitPartial:
		reason := "error"
		if doc.Reason != nil {
			reason = *doc.Reason
		}
		if err, ok := reasons[reason]; ok {
			return nil, fmt.Errorf("%w: %s", err, doc.Command)
		}
		return nil, fmt.Errorf("%w: %s failed (%s)", ErrInternal, doc.Command, reason)
	}
	return nil, fmt.Errorf("%w: %s said %s with exit status %d", ErrInternal, doc.Command, doc.Status, doc.Exit)
}
