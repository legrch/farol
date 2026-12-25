package continuity

import (
	"context"
	"errors"
	"testing"

	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

type custody struct {
	state          journal.Custody
	readErr        error
	qualified      bool
	qualifications int
}

func (c *custody) TransitionStatus(context.Context) (journal.Custody, error) {
	return c.state, c.readErr
}

func (c *custody) CurrentContinuityQualified(context.Context) error {
	c.qualifications++
	if !c.qualified {
		return errors.New("not current")
	}
	return nil
}

func entry(id string, phase journal.Phase) journal.Entry {
	return journal.Entry{Request: journal.Request{OperationID: id}, Phase: phase}
}

func custodyOf(restricted, present bool, entries ...journal.Entry) journal.Custody {
	return journal.Custody{Present: present, Restricted: restricted, Delivery: "not_recorded", Journal: journal.Journal{Entries: entries}}
}

func statusOf(t *testing.T, c *custody) (*StatusResult, error) {
	t.Helper()
	service, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	return service.Status(context.Background(), StatusQuery{})
}

func TestStatusIsUnavailableForANilServiceOrContext(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	service, _ := New(&custody{state: custodyOf(false, true)})
	for name, call := range map[string]func() (*StatusResult, error){
		"nil service": func() (*StatusResult, error) { return (*Service)(nil).Status(context.Background(), StatusQuery{}) },
		"nil context": func() (*StatusResult, error) { return service.Status(nil, StatusQuery{}) },
		"cancelled":   func() (*StatusResult, error) { return service.Status(cancelled, StatusQuery{}) },
	} {
		if _, err := call(); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestStatusPassesACustodyReadErrorThrough(t *testing.T) {
	failure := errors.New("read failed")
	if _, err := statusOf(t, &custody{readErr: failure}); err != failure {
		t.Fatal(err)
	}
}

func TestStatusRefusesARecordedDeliveryClaim(t *testing.T) {
	state := custodyOf(false, true)
	state.Delivery = "recorded"
	if _, err := statusOf(t, &custody{state: state}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestStatusReportsAtMostOnePendingEntry(t *testing.T) {
	c := &custody{state: custodyOf(true, true, entry("a", journal.Intent), entry("b", journal.Prepared))}
	if _, err := statusOf(t, c); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	discharged := entry("a", journal.Intent)
	discharged.DischargedBy = "b"
	c = &custody{state: custodyOf(true, true, discharged, entry("b", journal.Refused), entry("c", journal.WithdrawIntent))}
	status, err := statusOf(t, c)
	if err != nil || status.PendingOperationID == nil || *status.PendingOperationID != "c" || *status.PendingPhase != "withdraw_intent" || status.EntryCount != 3 {
		t.Fatalf("%+v %v", status, err)
	}
}

func TestStatusQualifiesOnlyAnUnrestrictedPresentCustody(t *testing.T) {
	for _, c := range []struct {
		name               string
		restricted, preset bool
		qualified, want    bool
		probes             int
	}{
		{"restricted", true, true, true, false, 0},
		{"absent", false, false, true, false, 0},
		{"current", false, true, true, true, 1},
		{"not current", false, true, false, false, 1},
	} {
		f := &custody{state: custodyOf(c.restricted, c.preset, entry("a", journal.Committed)), qualified: c.qualified}
		status, err := statusOf(t, f)
		if err != nil || status.CurrentQualified != c.want || f.qualifications != c.probes || status.PendingOperationID != nil {
			t.Fatalf("%s: %+v %v probes=%d", c.name, status, err, f.qualifications)
		}
	}
}
