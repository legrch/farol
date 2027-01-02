package session

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	maximumCompletion  = 8 * 1024
	maximumRetirement  = 8 * 1024
	maximumPublication = 2 * 1024 * 1024
	// largest is Number.MAX_SAFE_INTEGER.
	largest = 1<<53 - 1
)

// Limits are the budgets a store is opened with, in bytes of a record except
// for Content, which bounds checkpoint content, and Retention, a count.
type Limits struct {
	Session    int
	Content    int
	Checkpoint int
	Original   int
	Summary    int
	Attempt    int
	Retention  int
}

func Defaults() Limits {
	return Limits{
		Session:    64 * 1024,
		Content:    256 * 1024,
		Checkpoint: 384 * 1024,
		Original:   1024 * 1024,
		Summary:    384 * 1024,
		Attempt:    16 * 1024,
		Retention:  8,
	}
}

// Check names the first budget that is not a positive safe integer.
func (l Limits) Check() error {
	for _, budget := range []struct {
		value int
		code  Code
	}{
		{l.Session, "CONTEXT_SESSION_BUDGET_INVALID"},
		{l.Content, "CHECKPOINT_CONTENT_BUDGET_INVALID"},
		{l.Checkpoint, "CHECKPOINT_RECORD_BUDGET_INVALID"},
		{l.Original, "CONTEXT_SOURCE_BUDGET_INVALID"},
		{l.Summary, "CONTEXT_SUMMARY_BUDGET_INVALID"},
		{l.Attempt, "CONTEXT_SUMMARY_ATTEMPT_BUDGET_INVALID"},
		{l.Retention, "CHECKPOINT_RETENTION_INVALID"},
	} {
		if budget.value < 1 || int64(budget.value) > largest {
			return budget.code
		}
	}
	return nil
}

// Policy is the budgets a publication is bound to.
type Policy struct {
	Limits Limits
}

var policyFields = []string{
	"maximumSessionBytes", "maximumCheckpointContentBytes", "maximumCheckpointRecordBytes",
	"maximumSourceRecordBytes", "maximumSummaryRecordBytes", "maximumSummaryAttemptRecordBytes",
	"maxCheckpointsPerTask",
}

func (p Policy) value() codec.Object {
	l := p.Limits
	out := codec.Object{{
		Name:  "schemaVersion",
		Value: 1.0,
	}}
	for i, budget := range []int{l.Session, l.Content, l.Checkpoint, l.Original, l.Summary, l.Attempt, l.Retention} {
		out = append(out, codec.Member{
			Name:  policyFields[i],
			Value: float64(budget),
		})
	}
	return append(out, codec.Member{
		Name:  "maximumPublicationRecordBytes",
		Value: float64(maximumPublication),
	})
}

func readPolicy(value any) (Policy, bool) {
	f, ok := session.Fields(value, append([]string{"schemaVersion", "maximumPublicationRecordBytes"}, policyFields...)...)
	if !ok || f["schemaVersion"] != 1.0 || f["maximumPublicationRecordBytes"] != float64(maximumPublication) {
		return Policy{}, false
	}
	var l Limits
	for i, into := range []*int{&l.Session, &l.Content, &l.Checkpoint, &l.Original, &l.Summary, &l.Attempt, &l.Retention} {
		budget, ok := session.Positive(f[policyFields[i]])
		if !ok {
			return Policy{}, false
		}
		*into = int(budget)
	}
	return Policy{l}, true
}

// Class is how one kind of record is bounded and classified. A sealed record is
// created once and never replaced, so a second name on it is a publication that
// stopped before removing its temporary.
type Class struct {
	Code      string
	Oversized string
	Maximum   int
	Sealed    bool
}

func (l Limits) SessionClass() Class {
	return Class{
		Code:      sessionCode,
		Oversized: sessionCode + "_OVERSIZED",
		Maximum:   l.Session,
	}
}

func (l Limits) CheckpointClass() Class {
	return Class{
		Code:      checkpointCode,
		Oversized: "CHECKPOINT_RECORD_OVERSIZED",
		Maximum:   l.Checkpoint,
		Sealed:    true,
	}
}

func (l Limits) OriginalClass() Class {
	return Class{
		Code:      sourceCode,
		Oversized: sourceCode + "_OVERSIZED",
		Maximum:   l.Original,
		Sealed:    true,
	}
}

func (l Limits) SummaryClass() Class {
	return Class{
		Code:      summaryCode,
		Oversized: summaryCode + "_OVERSIZED",
		Maximum:   l.Summary,
	}
}

func (l Limits) AttemptClass() Class {
	return Class{
		Code:      attemptCode,
		Oversized: attemptCode + "_OVERSIZED",
		Maximum:   l.Attempt,
	}
}

func (l Limits) RetirementClass() Class {
	return Class{
		Code:      retirementCode,
		Oversized: retirementCode + "_OVERSIZED",
		Maximum:   maximumRetirement,
	}
}

// AdmissionClass and LeaseClass share the session's budget.
func (l Limits) AdmissionClass() Class {
	return Class{
		Code:      admissionCode,
		Oversized: admissionCode + "_OVERSIZED",
		Maximum:   l.Session,
		Sealed:    true,
	}
}

func (l Limits) LeaseClass() Class {
	return Class{
		Code:      leaseCode,
		Oversized: leaseCode + "_OVERSIZED",
		Maximum:   l.Session,
		Sealed:    true,
	}
}

func (l Limits) CompletionClass() Class {
	return Class{
		Code:      completionCode,
		Oversized: completionCode + "_OVERSIZED",
		Maximum:   maximumCompletion,
		Sealed:    true,
	}
}

func (l Limits) PublicationClass() Class {
	return Class{
		Code:      publicationCode,
		Oversized: publicationCode + "_OVERSIZED",
		Maximum:   maximumPublication,
		Sealed:    true,
	}
}
