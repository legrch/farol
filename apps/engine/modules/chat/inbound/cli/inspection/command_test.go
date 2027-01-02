package inspection

import (
	"context"
	"testing"

	inspectionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func TestBoundRecorderRefusesWithoutAClock(t *testing.T) {
	records := inspectionsvc.New(inspectionsvc.Deps{})
	var deps Deps
	Bind(&deps, func(reply func(recovery.Acknowledgement) error) inspectionsvc.Recorder {
		return inspectionsvc.For(records, reply)
	})
	err := deps.Record(context.Background(), inspectionsvc.RecordTerminalCommand{}, nil)
	if err != domain.ErrHandoffInvalid {
		t.Fatal(err)
	}
}
