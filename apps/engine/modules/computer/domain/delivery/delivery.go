// Package delivery holds the one pending edit whose answer the settings
// document remembers.
package delivery

import (
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Identity is selected by trusted composition. Generation is the current
// computer publication, not a replacement for the original pending generation.
type Identity struct {
	ProfileID, OwnerID, ComputerID string
	Generation                     uint64
}

// Valid reports an identity the delivery can serve: a profile and a computer as
// version 4 UUIDs, an owner and a generation.
func (i Identity) Valid() bool {
	return uuid.V4(i.ProfileID) && mutation.Identifier(i.OwnerID, 80) && uuid.V4(i.ComputerID) && i.Generation > 0 && i.Generation <= mutation.MaxSafeInteger
}

// Same reports the same profile, owner and computer, whatever the generation.
func (i Identity) Same(other Identity) bool {
	return i.ProfileID == other.ProfileID && i.OwnerID == other.OwnerID && i.ComputerID == other.ComputerID
}

// Pending is the edit the settings document says is still undelivered. It
// persists correlation only: the text of the edit remains in a live Permit. An
// empty Backend is an edit of the historical journal, which this delivery never
// owned.
type Pending struct {
	Backend                                           string // go-owner-v2 of this engine.
	OperationID, ProfileID, WorkspaceID, RelativePath string
	ComputerGeneration                                uint64
	BeforeSHA256, SubmittedAt                         string // Raw SHA and injected UTC RFC3339 timestamp.
}

// Valid reports a pending edit in the stored form.
func (p Pending) Valid() bool {
	submitted, err := time.ParseInLocation(time.RFC3339Nano, p.SubmittedAt, time.UTC)
	return p.Backend == "go-owner-v2" && uuid.V4(p.OperationID) && uuid.V4(p.ProfileID) && p.ComputerGeneration > 0 && p.ComputerGeneration <= mutation.MaxSafeInteger && uuid.V4(p.WorkspaceID) && mutation.RelativePath(p.RelativePath) && mutation.SHA256(p.BeforeSHA256) && err == nil && strings.HasSuffix(p.SubmittedAt, "Z") && submitted.UnixMilli() > 0 && uint64(submitted.UnixMilli()) <= mutation.MaxSafeInteger
}

// Clone is a copy that shares nothing with p, nil of none.
func (p *Pending) Clone() *Pending {
	if p == nil {
		return nil
	}
	copy := *p
	return &copy
}

// Same reports the same pending edit, or none both times.
func (p *Pending) Same(other *Pending) bool {
	return p == nil && other == nil || p != nil && other != nil && *p == *other
}

// Snapshot is what a store of the delivery holds at one read.
type Snapshot struct {
	Revision uint64
	Current  Identity
	Pending  *Pending
	// True only for verified=null, reachable=unknown, outcomeUnknown=true
	// and the fixed "checking folder access" guidance, not merely verified=null.
	VerificationInvalidated bool
	// The folder that passed its check, empty for none. An invalidation withdraws
	// that, so after one it names the folder that was checked again.
	Checked string
	// Every approved folder, with when it last passed its check, empty where no
	// check of it stands. Only a Load gives them.
	Folders map[string]string
}

// Clone is a copy whose pending edit is its own.
func (s Snapshot) Clone() Snapshot {
	s.Pending = s.Pending.Clone()
	return s
}

// Same reports the same stored values. Folders, which only a Load gives, are
// not compared.
func (s Snapshot) Same(other Snapshot) bool {
	return s.VerificationInvalidated == other.VerificationInvalidated && s.Checked == other.Checked && s.Revision == other.Revision && s.Current == other.Current && s.Pending.Same(other.Pending)
}

// After is what the replacement of s by next must read back.
func (s Snapshot) After(next *Pending, invalidate bool, readback *Snapshot) Snapshot {
	wanted := Snapshot{Revision: s.Revision + 1, Current: s.Current, Pending: next, VerificationInvalidated: s.VerificationInvalidated || invalidate, Checked: s.Checked}
	if invalidate {
		wanted.Checked = ""
	}
	// An invalidation that takes Shell away changes what is approved, so the
	// writer moves the approval generation with it, by one.
	if invalidate && readback != nil && readback.Current.Generation == s.Current.Generation+1 {
		wanted.Current.Generation++
	}
	return wanted
}

// Change replaces the pending edit of exactly what was read.
type Change struct {
	InvalidateVerification bool     // One-way request; never reverify or widen authority.
	Expected               Snapshot // Revision, current identity and exact previous pending.
	Next                   *Pending
}

// Publication is what is known of one replacement.
type Publication uint8

const (
	Committed  Publication = iota + 1
	NotWritten             // Proven refusal before publication; no possible write.
	Unknown
)

// Saved is the answer of one replacement.
type Saved struct {
	Publication Publication
	Readback    *Snapshot // Required only for Committed: exact durable readback.
}

// IdentityOf names the delivery owner before the store supplies a generation.
func IdentityOf(root authority.PublicationIdentity) Identity {
	return Identity{OwnerID: root.OwnerID, ProfileID: root.ProfileID, ComputerID: root.ComputerID}
}
