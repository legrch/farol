package codex

import (
	"github.com/legrch/farol/pkg/kernel/domain/digest"
)

// FollowupSchemaKind names the independent source witness emitted by
// inspectCodexFollowupHostContract. The baseline create/status digest is not it.
const FollowupSchemaKind = "codex-followup-schema/v1"

type FollowupSchemaWitness struct {
	Kind, Protocol, BaseSchemaSHA256, SchemaSHA256 string
}

// FollowupQualification is supplied only by trusted composition. It binds the
// separate schema witness to the whole immutable selection and grant lifetime.
// It neither issues admission nor attests live account/permission support.
type FollowupQualification struct {
	Selection Selection
	Witness   FollowupSchemaWitness
}

func (q FollowupQualification) valid(s Selection) bool {
	w := q.Witness
	return q.Selection == s && w.Kind == FollowupSchemaKind && w.Protocol == s.Protocol &&
		w.BaseSchemaSHA256 == s.SchemaSHA256 && digest.Valid(w.SchemaSHA256) && w.SchemaSHA256 != s.SchemaSHA256
}
