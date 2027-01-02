package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestLimitRows(t *testing.T) {
	for _, row := range section(t, rows(t, "record"), "limits") {
		limits := Defaults()
		into := map[string]*int{
			"maximumSessionBytes":              &limits.Session,
			"maximumCheckpointContentBytes":    &limits.Content,
			"maximumCheckpointRecordBytes":     &limits.Checkpoint,
			"maximumSourceRecordBytes":         &limits.Original,
			"maximumSummaryRecordBytes":        &limits.Summary,
			"maximumSummaryAttemptRecordBytes": &limits.Attempt,
			"maxCheckpointsPerTask":            &limits.Retention,
		}
		options := string(session.Encode(row["options"]))
		for name, value := range members(row["options"]) {
			*into[name] = int(value.(float64))
		}
		err := limits.Check()
		if code := str(row["code"]); code != "" || err != nil {
			if err == nil || err.Error() != code {
				t.Errorf("%s: %v want %q", options, err, code)
			}
			continue
		}
		if got := string(session.Encode(Policy{limits}.value())); got != str(row["policy"]) {
			t.Errorf("%s: %s want %s", options, got, row["policy"])
		}
		read, ok := readPolicy(Policy{limits}.value())
		if !ok || read != (Policy{limits}) {
			t.Errorf("%s: the policy does not read back: %v", options, read)
		}
	}
}

func TestPolicyRefusesAnotherShape(t *testing.T) {
	base := Policy{Defaults()}.value()
	for i := range base {
		changed := append(codec.Object{}, base...)
		changed[i].Value = 0.0
		if _, ok := readPolicy(changed); ok {
			t.Errorf("%s accepted as zero", base[i].Name)
		}
		if _, ok := readPolicy(append(changed[:i:i], base[i+1:]...)); ok {
			t.Errorf("%s accepted as absent", base[i].Name)
		}
	}
}

func TestClasses(t *testing.T) {
	l := Limits{
		Session:    1,
		Content:    2,
		Checkpoint: 3,
		Original:   4,
		Summary:    5,
		Attempt:    6,
		Retention:  7,
	}
	for _, c := range []struct {
		got  Class
		want Class
	}{
		{l.SessionClass(), Class{"CONTEXT_STATE", "CONTEXT_STATE_OVERSIZED", 1, false}},
		{l.CheckpointClass(), Class{"CHECKPOINT_STATE", "CHECKPOINT_RECORD_OVERSIZED", 3, true}},
		{l.OriginalClass(), Class{"CONTEXT_SOURCE", "CONTEXT_SOURCE_OVERSIZED", 4, true}},
		{l.SummaryClass(), Class{"CONTEXT_SUMMARY", "CONTEXT_SUMMARY_OVERSIZED", 5, false}},
		{l.AttemptClass(), Class{"CONTEXT_SUMMARY_ATTEMPT", "CONTEXT_SUMMARY_ATTEMPT_OVERSIZED", 6, false}},
		{l.RetirementClass(), Class{"CONTEXT_RETIREMENT", "CONTEXT_RETIREMENT_OVERSIZED", 8 * 1024, false}},
		{l.AdmissionClass(), Class{"CONTEXT_ADMISSION", "CONTEXT_ADMISSION_OVERSIZED", 1, true}},
		{l.LeaseClass(), Class{"CONTEXT_LEASE", "CONTEXT_LEASE_OVERSIZED", 1, true}},
		{l.CompletionClass(), Class{"CONTEXT_COMPLETION", "CONTEXT_COMPLETION_OVERSIZED", 8 * 1024, true}},
		{l.PublicationClass(), Class{"CONTEXT_PUBLICATION", "CONTEXT_PUBLICATION_OVERSIZED", 2 * 1024 * 1024, true}},
	} {
		if c.got != c.want {
			t.Errorf("%+v want %+v", c.got, c.want)
		}
	}
}
