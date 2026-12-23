package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/domain/conversation"
)

func recovered(t *testing.T, d *disk) (*Service, RecoverResult) {
	t.Helper()
	service := started(t, d)
	got, err := service.Recover(context.Background(), RecoverCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return service, *got
}

func TestRecoverShowsWhatIsStored(t *testing.T) {
	unresolved := &conversation.Record{State: conversation.RecordUnresolved, OperationID: operation}
	for _, row := range []struct {
		record *conversation.Record
		want   RecoverResult
	}{
		{nil, RecoverResult{Known: told("new")}},
		{stored(), RecoverResult{Known: told("retained"), Address: address}},
		{unresolved, RecoverResult{Known: told("review_required")}},
	} {
		d := written(row.record)
		if _, got := recovered(t, d); got != row.want || d.saves != 0 {
			t.Error(row.want, got, d.saves)
		}
	}
}

// An address that is not canonical, one with a host outside ASCII included, is
// reported as unavailable and stays on disk.
func TestRecoverRefusesAnAddressThatIsNotCanonical(t *testing.T) {
	for _, other := range []string{
		"https://чатгпт.com/c/12345678",
		"https://chatgpt.com.xn--p1ai/c/12345678",
		"https://example.com/elsewhere",
	} {
		record := stored()
		record.Address = other
		d := written(record)
		service := started(t, d)
		got, err := service.Recover(context.Background(), RecoverCommand{})
		if got != nil || !errors.Is(err, ErrCorrupt) {
			t.Error(other, got, err)
		}
		if removed, err := service.Remove(context.Background(), RemoveCommand{}); removed != nil || !errors.Is(err, ErrUnavailable) {
			t.Error(other, removed, err)
		}
		if d.saves != 0 || d.record != record {
			t.Error(other, "the file was touched")
		}
	}
}

func TestRecoverOpensTheFixtureOnlyWithItsOrigin(t *testing.T) {
	record := stored()
	record.Address = "http://127.0.0.1:4173/chatgpt/c/12345678"
	got, err := started(t, written(record)).Recover(context.Background(), RecoverCommand{FixtureOrigin: "http://127.0.0.1:4173"})
	if err != nil || got.Address != record.Address {
		t.Error(got, err)
	}
	if _, err := started(t, written(record)).Recover(context.Background(), RecoverCommand{}); !errors.Is(err, ErrCorrupt) {
		t.Error(err)
	}
}
