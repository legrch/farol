package custody

import (
	"context"
	"testing"
	"time"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// answeringRecords answers the record of an attachment as scripted.
type answeringRecords struct {
	*fake
	answer connector.Recorded
}

func (r answeringRecords) Attach(context.Context, connector.AttachmentProof, *connector.AppScope, time.Time, func() bool) connector.Recorded {
	return r.answer
}

// busySlot is a slot that a start or a change holds.
type busySlot struct{}

func (busySlot) Check() (func(), bool)      { return nil, false }
func (busySlot) Send() (func(), bool)       { return nil, false }
func (busySlot) Hold(func()) (func(), bool) { return nil, false }

func admitted() bool { return true }

// The table is what the desktop made of the same answers, when it asked for the
// record itself.
func TestACheckIsToldWhatBecameOfItsRecord(t *testing.T) {
	for _, c := range []struct {
		status Status
		code   string
		want   connector.AttachmentRecord
	}{
		{Done, "", connector.AttachmentRecorded},
		{Refused, "SETTINGS_WRITE_FAILED", connector.AttachmentUnsaved},
		{Refused, "SETTINGS_NOT_SAVED", connector.AttachmentUnsaved},
		{Refused, "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART", connector.AttachmentChanged},
		{Refused, "SETTINGS_INPUT_INVALID", connector.AttachmentChanged},
		{Refused, "AUTHORITY_CHANGE_IN_PROGRESS", connector.AttachmentChanged},
		{Refused, "SETTINGS_UNAVAILABLE", connector.AttachmentChanged},
		{Unknown, "SETTINGS_WRITE_FAILED", connector.AttachmentUnsaved},
		{Unknown, "SETTINGS_UNAVAILABLE", connector.AttachmentUnsaved},
		{Unknown, "SETTINGS_SAVED_ACCESS_UNPROVEN", connector.AttachmentChanged},
		{Unknown, "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART", connector.AttachmentChanged},
		{Unknown, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", connector.AttachmentChanged},
	} {
		s, f := service(t)
		proven(f)
		s.deps.Records = answeringRecords{f, connector.Recorded{Status: c.status, Code: c.code}}
		if got := (Checks{Custody: s}).Attach(context.Background(), asked(), admitted); got != c.want {
			t.Error(c.status, c.code, got)
		}
	}
}

func TestACheckAttachesOverItsScopeAndFolder(t *testing.T) {
	s, f := service(t)
	proven(f)
	scope := asked()
	if got := (Checks{Custody: s}).Attach(context.Background(), scope, admitted); got != connector.AttachmentRecorded {
		t.Fatal(got)
	}
	if f.scoped == nil || !f.scoped.Same(scope) {
		t.Fatal("the writer was not given the scope", f.scoped)
	}
	if f.admitted == nil || !f.admitted() {
		t.Fatal("the writer was not given the admission")
	}
	s, f = service(t)
	proven(f)
	s.deps.Slot = busySlot{}
	if got := (Checks{Custody: s}).Attach(context.Background(), scope, admitted); got != connector.AttachmentChanged || len(f.calls) != 0 {
		t.Fatal("busy", got, f.calls)
	}
	s, f = service(t)
	proven(f)
	other := scope
	other.AppName = "Other"
	if got := (Checks{Custody: s}).Attach(context.Background(), other, admitted); got != connector.AttachmentChanged || len(f.calls) != 0 {
		t.Fatal("another scope", got, f.calls)
	}
}
