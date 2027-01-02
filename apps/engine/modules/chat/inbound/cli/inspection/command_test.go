package inspection

import (
	"context"
	"testing"

	inspectionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestBoundRecorderRefusesWithoutAClock(t *testing.T) {
	var deps Deps
	deps.Bind(inspectionsvc.New(inspectionsvc.Deps{}))
	got, err := deps.Record(context.Background(), inspectionsvc.RecordTerminalCommand{}, nil)
	if got != nil || err != domain.ErrHandoffInvalid {
		t.Fatal(got, err)
	}
}
