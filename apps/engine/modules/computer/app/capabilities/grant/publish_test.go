package grant

import (
	"context"
	"errors"
	"slices"
	"testing"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestPublishConnectorAdmitsOnceAndReadsBack(t *testing.T) {
	s := approvedStore()
	out, err := over(t, s).PublishConnector(context.Background(), launch())
	if err != nil || !out.OriginalPublished || out.Revision != 6 || !authority.SameParticipantCeiling(out.Participant, *s.live) {
		t.Fatal(out, err)
	}
	if !slices.Equal(s.calls, []string{"owner", "snapshot", "admit", "owner", "snapshot"}) {
		t.Fatal(s.calls)
	}
}

func TestPublishConnectorRefusalBeforeAdmitWritesNothing(t *testing.T) {
	for name, arrange := range map[string]func(*memberStore, *capabilityport.ConnectorLaunch){
		"profile":     func(_ *memberStore, in *capabilityport.ConnectorLaunch) { in.Host.ProfileID = "other" },
		"no approval": func(s *memberStore, _ *capabilityport.ConnectorLaunch) { s.approval = nil },
		"changed approval": func(_ *memberStore, in *capabilityport.ConnectorLaunch) {
			in.Approval.Capabilities = []authority.Capability{authority.List, authority.Read}
		},
		"persisted participant": func(s *memberStore, _ *capabilityport.ConnectorLaunch) { s.live = publishedStore().live },
		"last revision":         func(s *memberStore, _ *capabilityport.ConnectorLaunch) { s.revision = ^uint64(0) },
	} {
		s, in := approvedStore(), launch()
		arrange(s, &in)
		revision := s.revision
		out, err := over(t, s).PublishConnector(context.Background(), in)
		requireUnavailable(t, name, err)
		if out.OriginalPublished || s.count("admit") != 0 || s.revision != revision {
			t.Fatal(name, "wrote", s.calls)
		}
	}
}

func TestPublishConnectorKeepsTheClassOfACleanAdmitError(t *testing.T) {
	for name, cause := range map[string]error{
		"refused":        authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"),
		"unavailable":    kernel.New(kernel.Unavailable, "NOT_READY"),
		"marked unknown": kernel.New(kernel.Unknown, "COMMIT_UNKNOWN"),
	} {
		s := approvedStore()
		s.admitErr = cause
		out, err := over(t, s).PublishConnector(context.Background(), launch())
		if err != cause || out.OriginalPublished || s.count("admit") != 1 {
			t.Fatal(name, "replaced", err, s.calls)
		}
	}
}

func TestPublishConnectorUnclassifiedAdmitErrorIsUnknown(t *testing.T) {
	cause := errors.New("lost reply")
	s := approvedStore()
	s.admitErr = cause
	_, err := over(t, s).PublishConnector(context.Background(), launch())
	requireUnconfirmed(t, "lost reply", err)
	if !errors.Is(err, cause) || s.count("admit") != 1 {
		t.Fatal(err, s.calls)
	}
}

func TestPublishConnectorFailureAfterAdmitIsUnknown(t *testing.T) {
	cause := authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	for name, arrange := range map[string]func(*memberStore){
		"no participant": func(s *memberStore) {
			s.admitted = func(*memberStore, *authority.Participant) *authority.Participant { return nil }
		},
		"changed participant": func(s *memberStore) {
			s.admitted = func(_ *memberStore, p *authority.Participant) *authority.Participant {
				changed := p.Clone()
				changed.ParticipantID = "other"
				return &changed
			}
		},
		"changed revision": func(s *memberStore) {
			s.admitted = func(s *memberStore, p *authority.Participant) *authority.Participant {
				s.revision++
				return p
			}
		},
		"approval read":    func(s *memberStore) { s.ownerErr = map[int]error{2: cause} },
		"participant read": func(s *memberStore) { s.snapshotErr = map[int]error{2: cause} },
		"participant gone": func(s *memberStore) {
			s.admitted = func(s *memberStore, p *authority.Participant) *authority.Participant {
				s.live = nil
				return p
			}
		},
	} {
		s := approvedStore()
		arrange(s)
		out, err := over(t, s).PublishConnector(context.Background(), launch())
		requireUnconfirmed(t, name, err)
		if out.OriginalPublished || s.count("admit") != 1 {
			t.Fatal(name, out, s.calls)
		}
	}
}
