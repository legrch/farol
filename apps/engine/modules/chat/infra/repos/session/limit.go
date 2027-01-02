package session

import (
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

const (
	maximumCompletion = 8 * 1024
	maximumRetirement = 8 * 1024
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
		code  document.Code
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
		Code:      document.SessionCode,
		Oversized: document.SessionCode + "_OVERSIZED",
		Maximum:   l.Session,
	}
}

func (l Limits) CheckpointClass() Class {
	return Class{
		Code:      document.CheckpointCode,
		Oversized: "CHECKPOINT_RECORD_OVERSIZED",
		Maximum:   l.Checkpoint,
		Sealed:    true,
	}
}

func (l Limits) OriginalClass() Class {
	return Class{
		Code:      document.SourceCode,
		Oversized: document.SourceCode + "_OVERSIZED",
		Maximum:   l.Original,
		Sealed:    true,
	}
}

func (l Limits) SummaryClass() Class {
	return Class{
		Code:      document.SummaryCode,
		Oversized: document.SummaryCode + "_OVERSIZED",
		Maximum:   l.Summary,
	}
}

func (l Limits) AttemptClass() Class {
	return Class{
		Code:      document.AttemptCode,
		Oversized: document.AttemptCode + "_OVERSIZED",
		Maximum:   l.Attempt,
	}
}

func (l Limits) RetirementClass() Class {
	return Class{
		Code:      document.RetirementCode,
		Oversized: document.RetirementCode + "_OVERSIZED",
		Maximum:   maximumRetirement,
	}
}

// AdmissionClass and LeaseClass share the session's budget.
func (l Limits) AdmissionClass() Class {
	return Class{
		Code:      document.AdmissionCode,
		Oversized: document.AdmissionCode + "_OVERSIZED",
		Maximum:   l.Session,
		Sealed:    true,
	}
}

func (l Limits) LeaseClass() Class {
	return Class{
		Code:      document.LeaseCode,
		Oversized: document.LeaseCode + "_OVERSIZED",
		Maximum:   l.Session,
		Sealed:    true,
	}
}

func (l Limits) CompletionClass() Class {
	return Class{
		Code:      document.CompletionCode,
		Oversized: document.CompletionCode + "_OVERSIZED",
		Maximum:   maximumCompletion,
		Sealed:    true,
	}
}

func (l Limits) PublicationClass() Class {
	return Class{
		Code:      document.PublicationCode,
		Oversized: document.PublicationCode + "_OVERSIZED",
		Maximum:   document.MaximumPublication,
		Sealed:    true,
	}
}
