package publication

import (
	"math"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Current is the root state one currentness check reads: the fence, the
// uncertainty and a copy of the record.
type Current struct {
	Revision          uint64
	Active, Exhausted bool
	// Withdrawing is a withdrawal under way: nothing is current beside it.
	Withdrawing bool
	Unknown     bool
	Known       *Known
}

// Matches checks the receipt under the borrowed fence and state gates.
// Settings needs no active Chat admission.
func (held Current) Matches(publication identity.Publication) bool {
	return !held.Unknown && !held.Exhausted && !held.Withdrawing && held.Revision != 0 &&
		publication.Fence == strconv.FormatUint(held.Revision, 10) &&
		held.Known != nil && held.Known.Publication == publication
}

// Known is one acknowledged publication: its receipt identity, the published
// approval, the opaque selection Task's publication peer derived for it, the
// standing renewal consent and the renewal state. The owner of the publication only
// stores the selection and hands it back. It keeps the record; every reader
// gets a copy.
type Known struct {
	Publication  identity.Publication
	Approval     authority.Approval
	Task         any
	Renewable    bool
	Current      *authority.Approval
	RefreshCount uint64
}

// currentApproval is the latest acknowledged approval: the last renewal's,
// or the published one.
func (k *Known) currentApproval() authority.Approval {
	if k.Current != nil {
		return k.Current.Clone()
	}
	return k.Approval.Clone()
}

// Expiry is when the latest acknowledged approval ends, zero without a record.
func (k *Known) Expiry() time.Time {
	if k == nil {
		return time.Time{}
	}
	return k.currentApproval().ExpiresAt
}

// Carried is the selection the record carries, nil without a record.
func (k *Known) Carried() any {
	if k == nil {
		return nil
	}
	return k.Task
}

// Fence is the fence the record was published at, and whether there is one.
func (k *Known) Fence() (string, bool) {
	if k == nil {
		return "", false
	}
	return k.Publication.Fence, true
}

// Renewed records one acknowledged renewal. The counter never wraps: at its end
// nothing is recorded and the answer is false.
func (k *Known) Renewed(approval authority.Approval) bool {
	if k.RefreshCount == math.MaxUint64 {
		return false
	}
	current := approval.Clone()
	k.Current = &current
	k.RefreshCount++
	return true
}

// Clone copies the record with its own published and renewed approvals,
// so no reader can change the root state; the caller holds R. Task stays
// shared: it is opaque here, and Amend replaces the value without changing it.
// Without a record it is nil.
func (k *Known) Clone() *Known {
	if k == nil {
		return nil
	}
	out := *k
	out.Approval = k.Approval.Clone()
	if k.Current != nil {
		current := k.Current.Clone()
		out.Current = &current
	}
	return &out
}
