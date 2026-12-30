package custody

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func recovery(t *testing.T, s *Service) *Recovery {
	t.Helper()
	out, err := s.Recovery(context.Background(), RecoveryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return out.Recovery
}

func TestARetainedReleaseLastsWhileTheDocumentStaysFenced(t *testing.T) {
	s, f := service(t)
	f.storeErr, f.answers["release"] = errors.Join(repo.CredentialKept), connector.RecordUnknown
	configure(t, s, otherKey, nil)
	held := recovery(t, s)
	if held == nil || held.TunnelID != nil || held.Generation != 3 || held.Revision != 8 {
		t.Fatal(held)
	}
	fenced := f.document
	for label, moved := range map[string]func(){
		"revision":   func() { f.document = fenced.With("revision", uint64(9)) },
		"generation": func() { f.document = fenced.With("connectors.secureMcp.generation", uint64(4)) },
		"released":   func() { f.document = fenced.With("setup.connect.outcomeUnknown", false) },
		"unshown":    func() { f.document = nil },
	} {
		s.retain(&retained{generation: 3, revision: 8})
		f.document = fenced
		if recovery(t, s) == nil {
			t.Fatal(label, "was dropped early")
		}
		moved()
		if recovery(t, s) != nil {
			t.Fatal(label, "kept")
		}
		f.document = fenced
		if recovery(t, s) != nil {
			t.Fatal(label, "came back")
		}
	}
}

func TestASourceThatMovedOnDropsTheSettlement(t *testing.T) {
	s, f := service(t)
	f.answers["complete"], f.sourceChanged = connector.RecordRefused, true
	if out := configure(t, s, otherKey, nil); out.Recovery != nil || out.Status != Unknown {
		t.Fatal(out.Status, out.Recovery)
	}
}

func TestRecoveryAnswersWhileAKeyChangeIsUnderWay(t *testing.T) {
	s, f := service(t)
	f.beforeStore = func() {
		if recovery(t, s) != nil {
			t.Error("nothing is retained yet")
		}
	}
	configure(t, s, otherKey, nil)
}
