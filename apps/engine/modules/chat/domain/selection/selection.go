package selection

import (
	"strings"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
)

// Selection is pinned by authorized composition/caller before admission. IDs
// are opaque non-secret references, never cookies/authentication or entitlement.
// The stable public route is farol/chatgpt; ModelID names the canonical mapped control; literal UI text stays in facts.
type Selection struct {
	Provider         string
	Alias            string
	AccountID        string
	ModelID          string
	Effort           string
	Mode             string
	ToolsEnabled     bool
	ConnectorID      string
	ConnectorGrantID string
}

func (s Selection) Valid() bool {
	if s.Provider != "farol" || s.Alias != "chatgpt" || !opaque.Valid(s.AccountID) || !opaque.Valid(s.ModelID) {
		return false
	}
	// Effort is an already-resolved route value. Chat does not impose a new
	// universal vendor enum or silently translate legacy values.
	if len(s.Effort) < 1 || len(s.Effort) > 40 || strings.IndexFunc(s.Effort, func(c rune) bool {
		return !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-')
	}) != -1 {
		return false
	}
	if s.Mode != "" && s.Mode != "standard" && s.Mode != "pro" {
		return false
	}
	if s.ToolsEnabled {
		return opaque.Valid(s.ConnectorID) && opaque.Valid(s.ConnectorGrantID)
	}
	return s.ConnectorID == "" && s.ConnectorGrantID == ""
}

// ModelResolution is an explicit mapping of the existing owner configuration,
// supplied by trusted composition. Zero means no resolution proof was supplied;
// requested selection alone never becomes configured/provider-verified evidence.
type ModelResolution struct {
	RequestedAlias    string
	RequestedExecutor string
	RequestedEffort   string
	RequestedMode     string
	Resolved          Selection
	ConfigSHA256      string
	TranslationID     string
}

func (r ModelResolution) Valid(selection Selection) bool {
	if r == (ModelResolution{}) {
		return true
	}
	if !opaque.Valid(r.RequestedAlias) || !opaque.Valid(r.RequestedExecutor) || r.Resolved != selection || !opaque.Valid(r.TranslationID) || len(r.ConfigSHA256) != 64 {
		return false
	}
	if r.RequestedEffort != "" && !opaque.Valid(r.RequestedEffort) {
		return false
	}
	if r.RequestedMode != "" && r.RequestedMode != selection.Mode {
		return false
	}
	return strings.IndexFunc(r.ConfigSHA256, func(c rune) bool { return !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) }) == -1
}

type Evidence struct {
	Requested         Selection
	Resolution        ModelResolution
	ResolutionSource  string
	Admitted          Selection
	AdmissionSource   string
	Observed          Facts
	PinnedSource      string
	ObservationSource string
	EvidenceID        string
}

// ModelRequest is what a start asks for. Nil preserves omission; a pointer to an
// empty string is an invalid request.
type ModelRequest struct {
	Harness       *string
	Model         *string
	Effort        *string
	RequestedMode *string
}

// BrowserProfile is trusted compiled capability metadata, never DOM text,
// observation, availability or admission proof. RuntimeModel names the existing
// configured ID; ModelID is the independently mapped canonical browser ID.
// DefaultEffort, when nonempty, is a resolved route value explicitly supported
// by at least one pair. Requests/configured defaults match only Requested.
type BrowserProfile struct {
	ID            string
	Executor      string
	RuntimeModel  string
	ModelID       string
	DefaultEffort string
	Mode          string
	Efforts       []BrowserEffort
	Required      RequiredControls
}

// BrowserEffort maps one requested effort to the route value.
type BrowserEffort struct {
	Requested string
	Resolved  string
}

// Capture contains only detached scalar values. Later settings or profile edits
// cannot change it. The owner pins its own value copy on the original read
// intent; this capture supplies no execution or admission grant.
type Capture struct {
	Selection  Selection
	Resolution ModelResolution
	Required   RequiredControls
}
