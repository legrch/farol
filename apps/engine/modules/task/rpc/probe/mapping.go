package probe

import (
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

// errText is a path that is not text: it would be saved as another path.
var errText = errors.New("a path that no answer can carry")

// checked spells the proofs as the settings save them.
func checked(found codex.Probed) (*taskv1.CodexProbeResponse, error) {
	if !utf8.ValidString(found.Path) {
		return nil, errText
	}
	host := &taskv1.CodexHost{ExecutablePath: found.Path, ExecutableSha256: found.SHA256, Version: found.Version,
		Protocol: found.Protocol, SchemaSha256: found.SchemaSHA256,
		Capabilities: &taskv1.CodexCapabilities{DynamicTools: true, CorrelatedToolCalls: true, DescendantObservation: true,
			CollabObservation: true, Compaction: true},
		TaskSource:   &taskv1.CodexTaskSource{Handoff: handoff(found), Followup: followup(found)},
		TaskControls: &taskv1.CodexTaskControls{Message: witness(found, codex.MessageKind, found.Message), Interrupt: witness(found, codex.InterruptKind, found.Interrupt)},
		TaskControlsRefused: &taskv1.CodexTaskControlsRefused{Message: optional(found.Message.Code),
			Interrupt: optional(found.Interrupt.Code)}}
	// Codex was read and has no message proof; a read that failed says nothing.
	if found.Message.Code == codex.MessageLacking {
		lacking := true
		host.TaskControls.MessageLacking = &lacking
	}
	return &taskv1.CodexProbeResponse{Status: "completed", Host: host}, nil
}

const (
	supported   = "supported"
	unavailable = "unavailable"
)

func handoff(found codex.Probed) *taskv1.CodexHandoffSource {
	source := &taskv1.CodexHandoffSource{ExecutablePath: found.Path, ExecutableSha256: found.SHA256,
		BaseSchemaSha256: found.SchemaSHA256, Status: unavailable, Code: optional(found.Handoff.Code)}
	if found.Handoff.Supported() {
		source.Status = supported
		source.Contract = &taskv1.CodexHandoffContract{Version: found.Version, Protocol: found.Protocol,
			SchemaSha256: found.Handoff.SchemaSHA256, ProjectBoundCreateStatus: true}
	}
	return source
}

func followup(found codex.Probed) *taskv1.CodexFollowupSource {
	source := &taskv1.CodexFollowupSource{ExecutablePath: found.Path, ExecutableSha256: found.SHA256,
		BaseSchemaSha256: found.SchemaSHA256, Status: unavailable, Code: optional(found.Followup.Code),
		Contract: witness(found, codex.FollowupKind, found.Followup)}
	if source.Contract != nil {
		source.Status = supported
	}
	return source
}

// witness is one proof beyond the handoff, nil where there is none.
func witness(found codex.Probed, kind string, proof codex.Witness) *taskv1.CodexSchemaWitness {
	if !proof.Supported() {
		return nil
	}
	return &taskv1.CodexSchemaWitness{Kind: kind, Protocol: found.Protocol, BaseSchemaSha256: proof.BaseSchemaSHA256,
		SchemaSha256: proof.SchemaSHA256}
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}
