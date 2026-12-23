package policy

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	service "github.com/legrch/farol/modules/computer/app/services/settings"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

type slot struct {
	held     settings.Slot
	status   string
	answer   repo.DocumentPublication
	failure  error
	replaced *service.ReplaceCommand
}

func (s *slot) Read(ctx context.Context, _ service.ReadQuery) (*service.ReadResult, error) {
	if _, limited := ctx.Deadline(); !limited {
		return nil, errors.New("unlimited")
	}
	return &service.ReadResult{Status: s.status, Slot: s.held}, s.failure
}

func (s *slot) Replace(_ context.Context, c service.ReplaceCommand) (*service.ReplaceResult, error) {
	s.replaced = &c
	return &service.ReplaceResult{Publication: s.answer, Slot: s.held}, s.failure
}

func TestSlots(t *testing.T) {
	held := settings.Slot{Revision: 3, ProfileID: "p", OwnerID: "o", ComputerID: "c", Generation: 2,
		Pending: &settings.Pending{OperationID: "op", ProfileID: "p", WorkspaceID: "w", RelativePath: "a",
			ComputerGeneration: 2, BeforeSHA256: "b", SubmittedAt: "t"}}
	owner := &slot{held: held, status: "ok", answer: repo.DocumentCommitted}
	slots := Slots{Owner: owner, Scope: settings.Scope{ProfileID: "p", OwnerID: "o"}}
	read, err := slots.Load(t.Context())
	if err != nil || read.Revision != 3 || read.Current.Generation != 2 || read.Pending.Backend != "go-owner-v2" {
		t.Fatalf("%+v %v", read, err)
	}
	// What was read is replaced over exactly itself.
	change := delivery.Change{Expected: read, Next: read.Pending, InvalidateVerification: true}
	result, err := slots.CompareAndSet(t.Context(), change)
	if err != nil || result.Publication != delivery.Committed || !reflect.DeepEqual(*result.Readback, read) ||
		!owner.replaced.Expected.Same(held) || *owner.replaced.Next != *held.Pending || !owner.replaced.Invalidate {
		t.Fatalf("%+v %+v %v", result, owner.replaced, err)
	}
	for publication, want := range map[repo.DocumentPublication]delivery.Publication{
		repo.DocumentNotWritten: delivery.NotWritten, repo.DocumentUnknown: delivery.PublicationUnknown,
	} {
		owner.answer = publication
		if got, err := slots.CompareAndSet(t.Context(), change); err != nil || got.Publication != want || got.Readback != nil {
			t.Errorf("%d: %+v %v", publication, got, err)
		}
	}
	// A record of another journal shape is never written.
	other := *read.Pending
	other.Backend, owner.replaced = "other", nil
	change.Next = &other
	if got, _ := slots.CompareAndSet(t.Context(), change); got.Publication != delivery.NotWritten || owner.replaced != nil {
		t.Fatalf("another shape: %+v", got)
	}
	owner.status = "unsupported"
	if _, err := slots.Load(t.Context()); err == nil {
		t.Fatal("an unrepresentable slot was read")
	}
	owner.failure = errors.New("lost")
	change.Next = nil
	if got, err := slots.CompareAndSet(t.Context(), change); err == nil || got.Publication != delivery.PublicationUnknown {
		t.Fatalf("a failed replacement: %+v %v", got, err)
	}
}
