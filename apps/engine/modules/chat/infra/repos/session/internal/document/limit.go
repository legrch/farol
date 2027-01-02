package document

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// MaximumPublication bounds a publication record, which states it.
const MaximumPublication = 2 * 1024 * 1024

// Policy is the budgets a publication is bound to, as its record states them.
type Policy struct {
	Session    int
	Content    int
	Checkpoint int
	Original   int
	Summary    int
	Attempt    int
	Retention  int
}

var policyFields = []string{
	"maximumSessionBytes", "maximumCheckpointContentBytes", "maximumCheckpointRecordBytes",
	"maximumSourceRecordBytes", "maximumSummaryRecordBytes", "maximumSummaryAttemptRecordBytes",
	"maxCheckpointsPerTask",
}

func (p Policy) value() codec.Object {
	out := codec.Object{{
		Name:  "schemaVersion",
		Value: 1.0,
	}}
	for i, budget := range []int{p.Session, p.Content, p.Checkpoint, p.Original, p.Summary, p.Attempt, p.Retention} {
		out = append(out, codec.Member{
			Name:  policyFields[i],
			Value: float64(budget),
		})
	}
	return append(out, codec.Member{
		Name:  "maximumPublicationRecordBytes",
		Value: float64(MaximumPublication),
	})
}

func readPolicy(value any) (Policy, bool) {
	f, ok := session.Fields(value, append([]string{"schemaVersion", "maximumPublicationRecordBytes"}, policyFields...)...)
	if !ok || f["schemaVersion"] != 1.0 || f["maximumPublicationRecordBytes"] != float64(MaximumPublication) {
		return Policy{}, false
	}
	var p Policy
	for i, into := range []*int{&p.Session, &p.Content, &p.Checkpoint, &p.Original, &p.Summary, &p.Attempt, &p.Retention} {
		budget, ok := session.Positive(f[policyFields[i]])
		if !ok {
			return Policy{}, false
		}
		*into = int(budget)
	}
	return p, true
}
