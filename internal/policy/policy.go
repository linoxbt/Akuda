// Package policy decides whether the gateway lets a request through. It holds
// every allow and deny rule and does no I/O. Anything it does not recognise is
// refused.
package policy

import (
	"net/http"
	"slices"
	"time"
)

// Machine is what the bucket record machines/<machine_id>.json says.
type Machine struct {
	ID        string
	Own       string    // lineage this machine may write, "" for none
	Read      []string  // lineages this machine may read
	ReadUntil time.Time // zero means the read grant is not valid
	FromCopy  bool      // what it may read is in the second bucket
}

// Lineage is what the bucket record lineages/<lineage_id>/meta.json says.
type Lineage struct {
	ID           string
	OwnerMachine string
}

// Facts is what the gateway found out about a caller.
type Facts struct {
	MachineID string   // who virtax says is calling, "" if it does not know
	Machine   *Machine // nil only if the record does not exist
	Own       *Lineage // record of Machine.Own, nil only if it does not exist

	// LookupErr is set if any lookup failed. A failed lookup is not a missing
	// record: it refuses everything, including whoami.
	LookupErr error
}

// Role is what a caller is to one lineage.
type Role string

const (
	RoleNone   Role = "none"
	RoleReader Role = "reader"
	RoleOwner  Role = "owner"
)

// Decision is the result. The zero value refuses.
type Decision struct {
	Allow  bool
	Status int // HTTP status to answer with when Allow is false
	Role   Role
	Reason string

	// WriteOnce means that the upload may only create the object. The gateway
	// must make the bucket enforce this, atomically, in the same request.
	WriteOnce bool

	// FromCopy means that the second bucket must answer, and never the first.
	FromCopy bool
}

func refuse(status int, role Role, reason string) Decision {
	return Decision{Status: status, Role: role, Reason: reason}
}

// OwnedLineage returns the lineage the caller owns, or "". The machine record
// and the lineage record must agree.
func (f Facts) OwnedLineage() string {
	if f.LookupErr != nil || f.MachineID == "" || f.Machine == nil || f.Own == nil {
		return ""
	}
	if f.Machine.ID != f.MachineID || f.Machine.Own == "" ||
		f.Own.ID != f.Machine.Own || f.Own.OwnerMachine != f.MachineID {
		return ""
	}
	return f.Own.ID
}

// RoleIn returns the caller's role in a lineage at a moment.
func (f Facts) RoleIn(lineage string, now time.Time) Role {
	if lineage == "" || f.LookupErr != nil || f.MachineID == "" {
		return RoleNone
	}
	if f.OwnedLineage() == lineage {
		return RoleOwner
	}
	if f.Machine != nil && f.Machine.ID == f.MachineID &&
		now.Before(f.Machine.ReadUntil) && slices.Contains(f.Machine.Read, lineage) {
		return RoleReader
	}
	return RoleNone
}

// Decide applies the gateway table in docs/SPEC.md to a request from Classify.
func Decide(f Facts, req Request, now time.Time) Decision {
	// 503 and not 403: the caller may well be the owner, and should retry.
	// It must never look like "you own nothing" or "no such object", because a
	// fork switches archiving off on the first and a restore ends on the second.
	if f.LookupErr != nil {
		return refuse(http.StatusServiceUnavailable, RoleNone, "lookup failed")
	}
	if f.MachineID == "" {
		return refuse(http.StatusForbidden, RoleNone, "caller is not a known machine")
	}
	if req.Action == ActionWhoAmI {
		return Decision{Allow: true, Role: f.RoleIn(f.OwnedLineage(), now), Reason: "own identity"}
	}

	role := f.RoleIn(req.Lineage, now)
	if req.Lineage == "" {
		return refuse(http.StatusForbidden, role, "outside a lineage archive")
	}

	switch req.Action {
	case ActionGetObject, ActionHeadObject, ActionListObjects:
		if role == RoleOwner || role == RoleReader {
			return Decision{Allow: true, Role: role, Reason: "may read lineage", FromCopy: role == RoleReader && f.Machine.FromCopy}
		}
		return refuse(http.StatusForbidden, role, "may not read lineage")

	case ActionPutObject, ActionCreateMultipart, ActionUploadPart,
		ActionCompleteMultipart, ActionAbortMultipart:
		if role == RoleOwner {
			// These two make an object appear. The rest only touch parts of an
			// upload that is not an object yet.
			once := req.Action == ActionPutObject || req.Action == ActionCompleteMultipart
			return Decision{Allow: true, Role: role, Reason: "owns lineage", WriteOnce: once}
		}
		return refuse(http.StatusForbidden, role, "does not own lineage")

	case ActionDeleteObject, ActionDeleteObjects:
		return refuse(http.StatusForbidden, role, "machines may not delete")
	case ActionCopyObject:
		return refuse(http.StatusForbidden, role, "machines may not copy")
	}
	return refuse(http.StatusForbidden, role, "operation is not allowed")
}
