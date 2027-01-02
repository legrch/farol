package grant

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestResumeConnectorReadsBackAndNeverWrites(t *testing.T) {
	s := publishedStore()
	out, err := over(t, s).ResumeConnector(context.Background(), launch())
	if err != nil || out.OriginalPublished || out.Revision != 5 || !authority.SameParticipantCeiling(out.Participant, *s.live) {
		t.Fatal(out, err)
	}
	if s.count("admit") != 0 || s.count("revoke") != 0 {
		t.Fatal("resume wrote", s.calls)
	}
}

func TestResumeConnectorRefusesAChangedRevision(t *testing.T) {
	s := publishedStore()
	c, err := New(Deps{
		Store:     &moving{s},
		ProfileID: "profile",
		Clock:     fixedClock{},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.ResumeConnector(context.Background(), launch())
	requireUnavailable(t, "changed revision", err)
	if out.Participant.ParticipantID != "" || s.count("admit") != 0 || s.count("revoke") != 0 {
		t.Fatal(out, s.calls)
	}
}

func TestResumeConnectorRefusals(t *testing.T) {
	for name, arrange := range map[string]func(*memberStore, *capabilityport.ConnectorLaunch){
		"profile": func(_ *memberStore, in *capabilityport.ConnectorLaunch) { in.Host.ProfileID = "other" },
		"absent":  func(s *memberStore, _ *capabilityport.ConnectorLaunch) { s.live = nil },
		"status failure": func(s *memberStore, _ *capabilityport.ConnectorLaunch) {
			s.statusErr = map[int]error{1: authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")}
		},
	} {
		s, in := publishedStore(), launch()
		arrange(s, &in)
		out, err := over(t, s).ResumeConnector(context.Background(), in)
		requireUnavailable(t, name, err)
		if out.Participant.ParticipantID != "" || s.count("admit") != 0 || s.count("revoke") != 0 {
			t.Fatal(name, out, s.calls)
		}
	}
}

// moving is a Store that another writer changes after the participant is read.
type moving struct {
	*memberStore
}

func (s *moving) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	err := s.memberStore.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: id,
		Inspect:       inspect,
	})
	s.revision++
	return err
}
