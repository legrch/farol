package proof

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// CodexPick names the Codex that is to be checked. The name may be a link. With
// Expected it has to lead to that file, and nothing else runs.
type CodexPick struct {
	Path     string
	Expected *Codex
}

// FailureOf is the closed failure of a check that ended with err.
func FailureOf(err error) domain.CodexFailure {
	var failed *domain.CodexFailure
	if errors.As(err, &failed) && failed != nil {
		return *failed
	}
	return domain.CodexFailure{Code: domain.CodexFailed}
}

// RecordedOf is the record of the failure: what the settings say of the saved
// Codex after it.
func RecordedOf(f domain.CodexFailure) settings.Change {
	if f.Code == domain.CodexIncompatible {
		return settings.HostFailed("unsupported", f.Version)
	}
	return settings.HostFailed("unreachable", "")
}

// Proof is what a check says of one part of a Task source: the digests that prove
// it, or the code of why it is not proven.
type Proof struct {
	Code             string
	BaseSchemaSHA256 string
	SchemaSHA256     string
}

// Supported reports a proof.
func (p Proof) Supported() bool {
	return p.Code == "" && p.SchemaSHA256 != ""
}

// Capabilities are what every Codex that passes the check has.
type Capabilities struct {
	DynamicTools          bool
	CorrelatedToolCalls   bool
	DescendantObservation bool
	CollabObservation     bool
	Compaction            bool
}

const (
	followupKind  = "codex-followup-schema/v1"
	messageKind   = "codex-message-schema/v1"
	interruptKind = "codex-interrupt-schema/v1"
)

// HostOf is what the settings save of a check that build made. It refuses a check
// whose parts contradict each other: what a Codex lacks is saved as a fact.
func HostOf(checked Checked, build string) (settings.Host, error) {
	source := func(proof Proof, contract *document.Object) *document.Object {
		side := document.New(document.PairOf("executablePath", checked.ExecutablePath), document.PairOf("executableSha256", checked.ExecutableSHA256),
			document.PairOf("baseSchemaSha256", checked.SchemaSHA256))
		if !proof.Supported() {
			return side.With("status", "unavailable").With("code", proof.Code)
		}
		return side.With("status", "supported").With("contract", contract)
	}
	handoff, followup := checked.Handoff, checked.Followup
	read, err := document.Host(document.New(document.PairOf("executablePath", checked.ExecutablePath), document.PairOf("executableSha256", checked.ExecutableSHA256),
		document.PairOf("version", checked.Version), document.PairOf("protocol", checked.Protocol), document.PairOf("schemaSha256", checked.SchemaSHA256), document.PairOf("buildId", build),
		document.PairOf("taskSource", document.New(
			document.PairOf("handoff", source(handoff, document.New(document.PairOf("version", checked.Version), document.PairOf("protocol", checked.Protocol),
				document.PairOf("schemaSha256", handoff.SchemaSHA256), document.PairOf("projectBoundCreateStatus", true)))),
			document.PairOf("followup", source(followup, document.New(document.PairOf("kind", followupKind), document.PairOf("protocol", checked.Protocol),
				document.PairOf("baseSchemaSha256", followup.BaseSchemaSHA256), document.PairOf("schemaSha256", followup.SchemaSHA256)))),
		))))
	if err != nil {
		return settings.Host{}, err
	}
	controls := checked.Controls
	if handoff.Supported() && handoff.BaseSchemaSHA256 != checked.SchemaSHA256 || controls.ExecutableSHA256 != checked.ExecutableSHA256 ||
		controls.MessageLacking && controls.Message != nil ||
		!controls.Message.over(messageKind, checked) || !controls.Interrupt.over(interruptKind, checked) {
		return settings.Host{}, domain.ErrCodexContradiction
	}
	return settings.Host{
		ExecutablePath:   checked.ExecutablePath,
		ExecutableSHA256: checked.ExecutableSHA256,
		Version:          checked.Version,
		Protocol:         checked.Protocol,
		SchemaSHA256:     checked.SchemaSHA256,
		BuildID:          build,
		TaskSource:       read.At("taskSource"),
	}, nil
}

// over reports a proof of that kind over the proven handoff, or none.
func (c *Control) over(kind string, checked Checked) bool {
	return c == nil || checked.Handoff.Supported() && c.Kind == kind && c.Protocol == checked.Protocol &&
		c.BaseSchemaSHA256 == checked.Handoff.SchemaSHA256 && c.SchemaSHA256 != ""
}

// SavedCodex names the saved Codex as one check began: its path, the generation of
// the hosts and when it was saved, which moves also where the same one is chosen
// again.
type SavedCodex struct {
	Path       string
	VerifiedAt string
	Generation uint64
}

// SavedCodexOf is that of d; its Path is empty where none is saved.
func SavedCodexOf(d *document.Object) SavedCodex {
	if d == nil {
		return SavedCodex{}
	}
	return SavedCodex{
		Path:       d.Text("nativeHosts.codex.executablePath"),
		VerifiedAt: d.Text("nativeHosts.codex.verifiedAt"),
		Generation: d.Count("nativeHosts.generation"),
	}
}

// StillOf makes change only over a document that has saved, and refuses it with
// AuthorityMoved over any other: what the owner chose, checked or removed while a
// check ran stands. A nil saved is not known and refuses nothing.
func StillOf(saved *SavedCodex, change settings.Change) settings.Change {
	return func(d *document.Object) (*document.Object, error) {
		if saved != nil && SavedCodexOf(d) != *saved {
			return nil, domain.ErrAuthorityMoved
		}
		return change(d)
	}
}

// WhileOf is StillOf for a change that says nothing about another saved Codex: over
// that it changes nothing.
func WhileOf(saved *SavedCodex, change settings.Change) settings.Change {
	still := StillOf(saved, change)
	return func(d *document.Object) (*document.Object, error) {
		next, err := still(d)
		if errors.Is(err, domain.ErrAuthorityMoved) {
			return d, nil
		}
		return next, err
	}
}

// CodexChoice names the Codex to check. Without a Path that is the saved one.
// Expected is the file that a search read there.
type CodexChoice struct {
	Path     string
	Expected *Codex
}
