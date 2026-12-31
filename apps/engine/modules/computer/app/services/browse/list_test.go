package browse

import (
	"context"
	"errors"
	"slices"
	"testing"

	browsecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// settingsProbe is one root that records what a listing asks of it.
type settingsProbe struct {
	*fixture
	calls        []string
	renew, lease error
}

func (p *settingsProbe) settings() *Service {
	list := p.native.list
	p.native.list = func(ctx context.Context, r client.ListRequest) (*client.ListResponse, error) {
		p.calls = append(p.calls, "list")
		return list(ctx, r)
	}
	folders := browsecap.New(browsecap.Dependencies{
		Native: func() client.Folders {
			if p.native.calls < 0 {
				return nil
			}
			return p.native
		},
		Clock: func() port.Clock { return p.clock }})
	return New(Dependencies{Folders: folders,
		Renew: func(context.Context) error { p.calls = append(p.calls, "renew"); return p.renew },
		Lease: func(_ context.Context, publication wire.Publication) (capability.CurrentOwnerApproval, error) {
			p.calls = append(p.calls, "lease "+publication.PublishOperationID)
			return p.current, p.lease
		}})
}

func TestSettingsReadUnderTheRenewedPublication(t *testing.T) {
	cause := errors.New("cause")
	held := ListQuery{Publication: wire.Publication{PublishOperationID: "publish"}, WorkspaceID: "work", RelativePath: "."}
	for name, test := range map[string]struct {
		change func(*settingsProbe, *ListQuery)
		calls  []string
		// unread is the code of a failed reading, and err any other failure.
		unread string
		err    error
	}{
		"complete":          {func(*settingsProbe, *ListQuery) {}, []string{"renew", "lease publish", "list"}, "", nil},
		"without workspace": {func(p *settingsProbe, _ *ListQuery) { p.native.calls = -1 }, nil, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", nil},
		"renewal":           {func(p *settingsProbe, _ *ListQuery) { p.renew = cause }, []string{"renew"}, "", cause},
		"lease":             {func(p *settingsProbe, _ *ListQuery) { p.lease = cause }, []string{"renew", "lease publish"}, "", cause},
		"unapproved folder": {func(_ *settingsProbe, q *ListQuery) { q.WorkspaceID = "other" }, []string{"renew", "lease publish"}, "AUTHORITY_PATH_DENIED", nil},
		"disk": {func(p *settingsProbe, _ *ListQuery) {
			p.native.list = func(context.Context, client.ListRequest) (*client.ListResponse, error) {
				return nil, authority.Fail("WORKSPACE_NOT_FOUND", "native-workspace")
			}
		}, []string{"renew", "lease publish", "list"}, "WORKSPACE_NOT_FOUND", nil},
	} {
		p, q := &settingsProbe{fixture: newFixture()}, held
		test.change(p, &q)
		out, err := p.settings().List(context.Background(), q)
		if !slices.Equal(p.calls, test.calls) {
			t.Error(name, "asked", p.calls)
		}
		var unread *Unread
		switch {
		case test.unread != "":
			if !errors.As(err, &unread) {
				t.Error(name, out, err)
				continue
			}
			assertFailure(t, out, unread.Cause, test.unread)
		case test.err != nil:
			if out != nil || err != test.err {
				t.Error(name, out, err)
			}
		default:
			if err != nil || !slices.Equal(out.Entries, []string{"file.txt", "folder/"}) || out.WorkspaceID != "work" {
				t.Error(name, out, err)
			}
		}
	}
}

// Only the renewal knows whether the root is unknown, so it is asked for a call
// that has ended too, and its answer stands.
func TestSettingsAskTheRenewalOfAnEndedCall(t *testing.T) {
	p := &settingsProbe{fixture: newFixture(), renew: errors.New("unknown")}
	ended, end := context.WithCancel(context.Background())
	end()
	if out, err := p.settings().List(ended, ListQuery{WorkspaceID: "work", RelativePath: "."}); out != nil || err != p.renew || !slices.Equal(p.calls, []string{"renew"}) {
		t.Fatal(out, err, p.calls)
	}
}

// A failed reading is none of the root's, whatever its cause is.
func TestUnreadDoesNotUnwrap(t *testing.T) {
	cause := errors.New("cause")
	if err := error(&Unread{Cause: cause}); errors.Is(err, cause) || err.Error() != "the folder was not read: cause" {
		t.Fatal(err)
	}
}
