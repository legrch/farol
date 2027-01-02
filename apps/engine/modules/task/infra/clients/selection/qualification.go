package selection

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

// FollowupSchemaKind names the independent source witness emitted by
// inspectCodexFollowupHostContract. The baseline create/status digest is not it.
const FollowupSchemaKind = "codex-followup-schema/v1"

type FollowupSchemaWitness struct {
	Kind             string
	Protocol         string
	BaseSchemaSHA256 string
	SchemaSHA256     string
}

// FollowupQualification is supplied only by trusted composition. It binds the
// separate schema witness to the whole immutable selection and grant lifetime.
// It neither issues admission nor attests live account/permission support.
type FollowupQualification struct {
	Selection Selection
	Witness   FollowupSchemaWitness
}

// ValidFollowup reports whether this witness qualifies the exact selection.
func ValidFollowup(q FollowupQualification, s Selection) bool {
	return q.Selection == s && q.Witness.covers(s, FollowupSchemaKind)
}

// covers holds for a witness of this kind over the selected baseline schema.
// The baseline digest itself never stands in for the independent one.
func (w FollowupSchemaWitness) covers(s Selection, kind string) bool {
	return w.Kind == kind && w.Protocol == s.Protocol &&
		w.BaseSchemaSHA256 == s.SchemaSHA256 && digest.Valid(w.SchemaSHA256) && w.SchemaSHA256 != s.SchemaSHA256
}

// MessageSchemaKind names the independent source witness that turn/start and
// turn/steer take a client message ID, the turn's user message gives it back and
// the items of a turn can be asked oldest first.
const MessageSchemaKind = "codex-message-schema/v1"

type MessageSchemaWitness FollowupSchemaWitness

// MessageQualification is supplied only by trusted composition and is bound like
// FollowupQualification. Zero leaves a handed off task without create and
// follow-up, as a lost start could not be known again, and refuses the lookup of
// one. It decides nothing else.
type MessageQualification struct {
	Selection Selection
	Witness   MessageSchemaWitness
}

// ValidMessage reports whether this witness qualifies the exact selection.
func ValidMessage(q MessageQualification, s Selection) bool {
	return q.Selection == s && FollowupSchemaWitness(q.Witness).covers(s, MessageSchemaKind)
}

// InterruptSchemaKind names the independent source witness of turn/interrupt.
// Neither the create/status digest nor the follow-up one stands for it.
const InterruptSchemaKind = "codex-interrupt-schema/v1"

type InterruptSchemaWitness FollowupSchemaWitness

// InterruptQualification is supplied only by trusted composition and is bound
// like FollowupQualification. Zero leaves Cancel unsupported.
type InterruptQualification struct {
	Selection Selection
	Witness   InterruptSchemaWitness
}

// ValidInterrupt reports whether this witness qualifies the exact selection.
func ValidInterrupt(q InterruptQualification, s Selection) bool {
	return q.Selection == s && FollowupSchemaWitness(q.Witness).covers(s, InterruptSchemaKind)
}
