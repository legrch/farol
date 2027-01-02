package inspection

import (
	"context"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	inspectionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func TestBoundRecorderReachesItsService(t *testing.T) {
	records := inspectionsvc.New(inspectionsvc.Deps{Profiles: unqualified{}})
	var deps Deps
	Bind(&deps, func(reply func(recovery.Acknowledgement) error) inspectionsvc.Recorder {
		return inspectionsvc.For(records, reply)
	})
	err := deps.Record(context.Background(), inspectionsvc.RecordTerminalCommand{}, nil)
	if err != domain.ErrHandoffInvalid {
		t.Fatal(err)
	}
}

// unqualified qualifies no profile, so the record goes no further.
type unqualified struct{}

func (unqualified) Qualify(recovery.RecoveryProfile) (clientport.QualifiedRecoveryProfile, error) {
	return nil, domain.ErrHandoffInvalid
}
