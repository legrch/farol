package delivery

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var (
	errInvalid         = errors.New("settings_delivery_invalid")
	errConflict        = errors.New("settings_delivery_conflict")
	errFenced          = errors.New("settings_delivery_publication_unknown")
	errNotWritten      = errors.New("settings_delivery_not_written")
	errNotReady        = errors.New("settings_delivery_result_not_ready")
	errCapacity        = errors.New("settings_delivery_retention_full")
	errEffectUnsettled = errors.New("settings_delivery_effect_unsettled")
)

const maxAttempts = 4096

type retention uint8

const (
	durable retention = iota + 1
	memoryOnly
)

// receipt binds the original pending, exact offered result and retention.
// Pointer identity is authority: a copied receipt cannot authorize ACK.
type receipt struct {
	pending      delivery.Pending
	result       mutation.Outcome
	retention    retention
	attempted    bool
	acknowledged bool
	ackErr       error
}

func (r *receipt) Binding() delivery.Pending {
	if r == nil {
		return delivery.Pending{}
	}
	return r.pending
}

func (r *receipt) Outcome() *mutation.Outcome {
	if r == nil {
		return nil
	}
	return r.result.Clone()
}

func (r *receipt) Retention() retention {
	if r == nil {
		return 0
	}
	return r.retention
}

type attempt struct {
	binding   delivery.Pending
	result    *mutation.Outcome
	receipt   *receipt
	settled   bool
	uncertain bool
	// checkedAt is when its folder had last passed a check as its receipt was
	// acknowledged. over says that the folder passed another one since, or is no
	// longer approved: what the lost edit left there is known, or out of reach.
	checkedAt string
	over      bool
}

// owner holds the attempts of one lifetime.
type owner struct {
	identity         delivery.Identity
	store            repoport.DeliveryStore
	outcomes         capabilityport.SettingsEdits
	attempts         map[string]*attempt
	publicationFence bool
	retired          bool
}

// newOwner injects all identity, storage, and outcome sources. The owner has
// no lock: the delivery calls it under its Gate alone.
// identity.Generation is ignored; current generation comes from a typed Load.
func newOwner(identity delivery.Identity, store repoport.DeliveryStore, outcomes capabilityport.SettingsEdits) (*owner, error) {
	if !identity.Valid() || store == nil || outcomes == nil {
		return nil, errInvalid
	}
	return &owner{
		identity: identity,
		store:    store,
		outcomes: outcomes,
		attempts: make(map[string]*attempt),
	}, nil
}

func (s *owner) retain(a *attempt, out *mutation.Outcome) {
	a.result = out.Clone()
	a.settled = out.Settled()
	if !a.settled && out.Phase != "prepared" {
		a.uncertain = true
	}
}

func live(ctx context.Context) error {
	if ctx == nil {
		return errInvalid
	}
	return ctx.Err()
}

func (s *owner) selection(p delivery.Pending) mutation.SettingsSelection {
	return mutation.SettingsSelection{
		OperationID:        p.OperationID,
		ProfileID:          p.ProfileID,
		OwnerID:            s.identity.OwnerID,
		ComputerID:         s.identity.ComputerID,
		ComputerGeneration: p.ComputerGeneration,
	}
}
