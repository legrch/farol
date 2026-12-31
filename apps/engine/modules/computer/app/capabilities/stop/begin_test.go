package stop

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

func TestOriginalStopOwnerDurablyAdmitsOriginalEffectBeforeNativeDispatch(t *testing.T) {
	owner, store, _ := originalStopService()
	entry, first, err := owner.Begin(context.Background(), originalStopSelection())
	if err != nil || !first || entry.Phase != journal.StopEffectIntent ||
		entry.Request.BootUUID != stopTestBoot ||
		entry.Request.ConnectorGeneration != "5" ||
		entry.Request.RuntimeID != "runtime" ||
		entry.Request.BackendGeneration != "backend" ||
		entry.Request.HostLifetimeID != "host" ||
		store.begins != 1 || store.advances != 1 {
		t.Fatal("trusted Go Stop intent not admitted before effect", err)
	}
	repeated, first, err := owner.Begin(context.Background(), originalStopSelection())
	if err != nil || first || repeated.Phase != journal.StopEffectIntent ||
		store.advances != 1 {
		t.Fatal("duplicate original was granted a second effect", err)
	}
}

func TestOriginalStopOwnerUnknownFirstIntentCannotDispatchStop(t *testing.T) {
	owner, store, _ := originalStopService()
	store.unknown = true
	_, first, err := owner.Begin(context.Background(), originalStopSelection())
	if !errors.Is(err, domain.ErrStopUnknown) || first || store.advances != 0 {
		t.Fatal("unknown admission was treated as Stop permit", err)
	}
}

func TestOriginalStopOwnerRefusesAnotherConnectorGeneration(t *testing.T) {
	owner, store, _ := originalStopService()
	other := originalStopSelection()
	other.ConnectorGeneration = "99"
	if _, first, err := owner.Begin(context.Background(), other); !errors.Is(err, domain.ErrStopRefused) || first || store.begins != 0 {
		t.Fatal("another generation was recorded", err)
	}
}
