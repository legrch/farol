package grant

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestWithdrawConnectorRevokesOnceAndReadsBack(t *testing.T) {
	s := publishedStore()
	if err := over(t, s).WithdrawConnector(context.Background(), "main"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.calls, []string{"status", "revoke", "status", "snapshot"}) {
		t.Fatal(s.calls)
	}
}

func TestWithdrawConnectorErrorUpToRevocationKeepsItsClass(t *testing.T) {
	cause := authority.Fail("COMPUTER_PARTICIPANT_NOT_FOUND", "participant")
	for name, c := range map[string]struct {
		arrange func(*memberStore)
		revokes int
	}{
		"status": {func(s *memberStore) { s.statusErr = map[int]error{1: cause} }, 0},
		"revoke": {func(s *memberStore) { s.revokeErr = cause }, 1},
	} {
		s := publishedStore()
		c.arrange(s)
		if err := over(t, s).WithdrawConnector(context.Background(), "main"); err != error(cause) || s.count("revoke") != c.revokes {
			t.Fatal(name, err, s.calls)
		}
	}
	s := publishedStore()
	s.revision = ^uint64(0)
	requireUnavailable(t, "last revision", over(t, s).WithdrawConnector(context.Background(), "main"))
	if s.count("revoke") != 0 {
		t.Fatal("wrote", s.calls)
	}
}

func TestWithdrawConnectorFailedReadbackIsUnknown(t *testing.T) {
	cause := authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	for name, arrange := range map[string]func(*memberStore){
		"status":            func(s *memberStore) { s.statusErr = map[int]error{2: cause} },
		"changed revision":  func(s *memberStore) { s.revoked = func(s *memberStore) { s.revision++ } },
		"participant read":  func(s *memberStore) { s.snapshotErr = map[int]error{1: cause} },
		"participant stays": func(s *memberStore) { p := s.live; s.revoked = func(s *memberStore) { s.live = p } },
	} {
		s := publishedStore()
		arrange(s)
		err := over(t, s).WithdrawConnector(context.Background(), "main")
		requireUnconfirmed(t, name, err)
		if s.count("revoke") != 1 {
			t.Fatal(name, s.calls)
		}
	}
}
