package document

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

// budgets are those a store is opened with unless a row says otherwise.
var budgets = Policy{
	Session:    64 * 1024,
	Content:    256 * 1024,
	Checkpoint: 384 * 1024,
	Original:   1024 * 1024,
	Summary:    384 * 1024,
	Attempt:    16 * 1024,
	Retention:  8,
}

func TestPolicyRows(t *testing.T) {
	read := 0
	for _, row := range retained.Section(t, retained.Rows(t, "record"), "limits") {
		if retained.Text(row["code"]) != "" {
			continue
		}
		policy := budgets
		into := map[string]*int{
			"maximumSessionBytes":              &policy.Session,
			"maximumCheckpointContentBytes":    &policy.Content,
			"maximumCheckpointRecordBytes":     &policy.Checkpoint,
			"maximumSourceRecordBytes":         &policy.Original,
			"maximumSummaryRecordBytes":        &policy.Summary,
			"maximumSummaryAttemptRecordBytes": &policy.Attempt,
			"maxCheckpointsPerTask":            &policy.Retention,
		}
		options := string(session.Encode(row["options"]))
		for name, value := range retained.Members(row["options"]) {
			*into[name] = int(value.(float64))
		}
		read++
		if got := string(session.Encode(policy.value())); got != retained.Text(row["policy"]) {
			t.Errorf("%s: %s want %s", options, got, row["policy"])
		}
		if back, ok := readPolicy(policy.value()); !ok || back != policy {
			t.Errorf("%s: the policy does not read back: %v", options, back)
		}
	}
	if read == 0 {
		t.Error("no accepted limits row")
	}
}

func TestPolicyRefusesAnotherShape(t *testing.T) {
	base := budgets.value()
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
