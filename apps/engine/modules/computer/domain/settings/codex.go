package settings

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// CodexPick names the Codex that is to be checked. The name may be a link. With
// Expected it has to lead to that file, and nothing else runs.
type CodexPick struct {
	Path     string
	Expected *Codex
}

// CodexCode is why a Codex was not found to be one, as the desktop has always
// spelled it.
type CodexCode string

const (
	CodexSelection    CodexCode = "CODEX_HOST_SELECTION_INVALID"
	CodexUnsafe       CodexCode = "CODEX_HOST_EXECUTABLE_UNSAFE"
	CodexStale        CodexCode = "CODEX_HOST_DISCOVERY_CANDIDATE_STALE"
	CodexFailed       CodexCode = "CODEX_HOST_PROBE_FAILED"
	CodexIncompatible CodexCode = "CODEX_HOST_INCOMPATIBLE"
)

// CodexFailure is a check that found nothing out. Version is that of an incompatible
// Codex, where one was read.
type CodexFailure struct {
	Code    CodexCode
	Version string
}

func (f *CodexFailure) Error() string {
	return string(f.Code)
}

// FailureOf is the closed failure of a check that ended with err.
func FailureOf(err error) CodexFailure {
	var failed *CodexFailure
	if errors.As(err, &failed) && failed != nil {
		return *failed
	}
	return CodexFailure{Code: CodexFailed}
}

// Recorded is the record of the failure: what the settings say of the saved Codex
// after it.
func (f CodexFailure) Recorded() Change {
	if f.Code == CodexIncompatible {
		return HostFailed("unsupported", f.Version)
	}
	return HostFailed("unreachable", "")
}

// Proof is what a check says of one part of a Task source: the digests that prove
// it, or the code of why it is not proven.
type Proof struct{ Code, BaseSchemaSHA256, SchemaSHA256 string }

// Supported reports a proof.
func (p Proof) Supported() bool {
	return p.Code == "" && p.SchemaSHA256 != ""
}

// Capabilities are what every Codex that passes the check has.
type Capabilities struct {
	DynamicTools, CorrelatedToolCalls, DescendantObservation, CollabObservation, Compaction bool
}

const (
	followupKind  = "codex-followup-schema/v1"
	messageKind   = "codex-message-schema/v1"
	interruptKind = "codex-interrupt-schema/v1"
)

// HostOf is what the settings save of a check that build made. It refuses a check
// whose parts contradict each other: what a Codex lacks is saved as a fact.
func HostOf(checked Checked, build string) (Host, error) {
	source := func(proof Proof, contract *document.Object) *document.Object {
		side := document.New(kv("executablePath", checked.ExecutablePath), kv("executableSha256", checked.ExecutableSHA256),
			kv("baseSchemaSha256", checked.SchemaSHA256))
		if !proof.Supported() {
			return side.With("status", "unavailable").With("code", proof.Code)
		}
		return side.With("status", "supported").With("contract", contract)
	}
	handoff, followup := checked.Handoff, checked.Followup
	read, err := document.Host(document.New(kv("executablePath", checked.ExecutablePath), kv("executableSha256", checked.ExecutableSHA256),
		kv("version", checked.Version), kv("protocol", checked.Protocol), kv("schemaSha256", checked.SchemaSHA256), kv("buildId", build),
		kv("taskSource", document.New(
			kv("handoff", source(handoff, document.New(kv("version", checked.Version), kv("protocol", checked.Protocol),
				kv("schemaSha256", handoff.SchemaSHA256), kv("projectBoundCreateStatus", true)))),
			kv("followup", source(followup, document.New(kv("kind", followupKind), kv("protocol", checked.Protocol),
				kv("baseSchemaSha256", followup.BaseSchemaSHA256), kv("schemaSha256", followup.SchemaSHA256)))),
		))))
	if err != nil {
		return Host{}, err
	}
	controls := checked.Controls
	if handoff.Supported() && handoff.BaseSchemaSHA256 != checked.SchemaSHA256 || controls.ExecutableSHA256 != checked.ExecutableSHA256 ||
		controls.MessageLacking && controls.Message != nil ||
		!controls.Message.over(messageKind, checked) || !controls.Interrupt.over(interruptKind, checked) {
		return Host{}, domain.ErrCodexContradiction
	}
	return Host{ExecutablePath: checked.ExecutablePath, ExecutableSHA256: checked.ExecutableSHA256, Version: checked.Version,
		Protocol: checked.Protocol, SchemaSHA256: checked.SchemaSHA256, BuildID: build, TaskSource: read.At("taskSource")}, nil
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
	Path, VerifiedAt string
	Generation       uint64
}

// SavedCodexOf is that of d; its Path is empty where none is saved.
func SavedCodexOf(d *document.Object) SavedCodex {
	if d == nil {
		return SavedCodex{}
	}
	return SavedCodex{Path: d.Text("nativeHosts.codex.executablePath"), VerifiedAt: d.Text("nativeHosts.codex.verifiedAt"),
		Generation: d.Count("nativeHosts.generation")}
}

// StillOf makes change only over a document that has saved, and refuses it with
// AuthorityMoved over any other: what the owner chose, checked or removed while a
// check ran stands. A nil saved is not known and refuses nothing.
func StillOf(saved *SavedCodex, change Change) Change {
	return func(d *document.Object) (*document.Object, error) {
		if saved != nil && SavedCodexOf(d) != *saved {
			return nil, domain.ErrAuthorityMoved
		}
		return change(d)
	}
}

// WhileOf is StillOf for a change that says nothing about another saved Codex: over
// that it changes nothing.
func WhileOf(saved *SavedCodex, change Change) Change {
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
