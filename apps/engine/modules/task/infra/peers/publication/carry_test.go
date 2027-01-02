package publication

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	computerapprovalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	taskapprovalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
)

// joinFunc answers what one publication carries.
type joinFunc func(context.Context, *publication.Facts, publication.Grant) (*publication.Publication, error)

func (f joinFunc) FindPublication(ctx context.Context, input capabilityport.FindPublicationParams) (*publication.Publication, error) {
	facts, grant := input.Facts, input.Grant

	return f(ctx, facts, grant)
}

// The join is given the facts value for value and the grant of the published
// approval, and the publication carries exactly what it answered.
func TestCarryJoinsUnderTheApprovalsGrant(t *testing.T) {
	ctx := context.Background()
	grant := computerapprovalpeer.Response{
		Generation: 9,
		ExpiresAt:  time.Unix(1900000000, 0),
		Workspaces: []computerapprovalpeer.Workspace{{
			WorkspaceID:        "work",
			Root:               "/work",
			Access:             "write",
			GitCommonDirectory: "/git",
			HistoryApproved:    true,
		}},
		Excluded: []string{"other"},
	}
	joined := &publication.Publication{
		Binding:        task.Binding{Model: "joined"},
		HostGeneration: 4,
	}
	var given publication.Grant
	var seen *publication.Facts
	carrier := Carrier{Join: joinFunc(func(_ context.Context, facts *publication.Facts, grant publication.Grant) (*publication.Publication, error) {
		seen, given = facts, grant
		return joined, nil
	})}
	out, err := carrier.Carry(ctx, &sourcepeer.Facts{
		Settings:  []byte("facts"),
		NowMillis: 5,
		Controls: &sourcepeer.Controls{
			ExecutableSHA256: "executable",
			MessageLacking:   true,
			Message: &sourcepeer.Control{
				Kind:             "message",
				Protocol:         "p",
				BaseSchemaSHA256: "b",
				SchemaSHA256:     "s",
			},
		},
	}, grant)
	carried := Selected(out)
	want := &publication.Facts{
		Snapshot:  []byte("facts"),
		NowMillis: 5,
		Controls: &publication.Controls{
			ExecutableSHA256: "executable",
			MessageLacking:   true,
			Message: &publication.Control{
				Kind:             "message",
				Protocol:         "p",
				BaseSchemaSHA256: "b",
				SchemaSHA256:     "s",
			},
		},
	}
	if err != nil || !reflect.DeepEqual(seen, want) || !reflect.DeepEqual(given, taskapprovalpeer.Grant(grant)) || given.Generation != 9 ||
		carried.Codex == nil || *carried.Codex != *selectionclient.Published(joined) {
		t.Fatal(out, err, seen, given)
	}
	if _, err := carrier.Carry(ctx, &sourcepeer.Facts{}, grant); err != nil || seen.Controls != nil {
		t.Fatal("a measurement was invented", seen, err)
	}
	// A publication without Task metadata still carries its empty selection.
	none := Carrier{Join: joinFunc(func(_ context.Context, facts *publication.Facts, _ publication.Grant) (*publication.Publication, error) {
		if facts != nil {
			t.Error("omitted facts were invented")
		}
		return nil, nil
	})}
	out, err = none.Carry(ctx, nil, grant)
	if held, ok := out.(*Selection); err != nil || !ok || *held != (Selection{}) {
		t.Fatal(out, err)
	}
	refused := errors.New("refused")
	out, err = Carrier{Join: joinFunc(func(context.Context, *publication.Facts, publication.Grant) (*publication.Publication, error) {
		return joined, refused
	})}.Carry(ctx, nil, grant)
	if out != nil || err != refused {
		t.Fatal("a refused join was carried", out, err)
	}
}
