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
	begun, err := owner.Begin(context.Background(), originalStopSelection())
	if err != nil || !begun.First || begun.Entry.Phase != journal.StopEffectIntent ||
		begun.Entry.Request.BootUUID != stopTestBoot ||
		begun.Entry.Request.ConnectorGeneration != "5" ||
		begun.Entry.Request.RuntimeID != "runtime" ||
		begun.Entry.Request.BackendGeneration != "backend" ||
		begun.Entry.Request.HostLifetimeID != "host" ||
		store.begins != 1 || store.advances != 1 {
		t.Fatal("trusted Go Stop intent not admitted before effect", err)
	}
	repeated, err := owner.Begin(context.Background(), originalStopSelection())
	if err != nil || repeated.First || repeated.Entry.Phase != journal.StopEffectIntent ||
		store.advances != 1 {
		t.Fatal("duplicate original was granted a second effect", err)
	}
}

func TestOriginalStopOwnerUnknownFirstIntentCannotDispatchStop(t *testing.T) {
	owner, store, _ := originalStopService()
	store.unknown = true
	result, err := owner.Begin(context.Background(), originalStopSelection())
	if !errors.Is(err, domain.ErrStopUnknown) || result != nil || store.advances != 0 {
		t.Fatal("unknown admission was treated as Stop permit", err)
	}
}

func TestOriginalStopOwnerRefusesAnotherConnectorGeneration(t *testing.T) {
	owner, store, _ := originalStopService()
	other := originalStopSelection()
	other.ConnectorGeneration = "99"
	if result, err := owner.Begin(context.Background(), other); !errors.Is(err, domain.ErrStopRefused) || result != nil || store.begins != 0 {
		t.Fatal("another generation was recorded", err)
	}
}
