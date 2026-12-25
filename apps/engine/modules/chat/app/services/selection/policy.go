// Package selection resolves existing settings.tasks through an explicitly
// supported compiled browser route. It owns no settings, registry or executor.
package selection

import (
	"strings"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

type Code string

func (c Code) Error() string { return string(c) }

const (
	ConfigInvalid      Code = "CHAT_MODEL_CONFIG_INVALID"
	RequestInvalid     Code = "CHAT_MODEL_REQUEST_INVALID"
	HarnessMissing     Code = "CHAT_MODEL_HARNESS_MISSING"
	HarnessUnsupported Code = "CHAT_MODEL_HARNESS_UNSUPPORTED"
	ModelMissing       Code = "CHAT_MODEL_MISSING"
	ProfileInvalid     Code = "CHAT_MODEL_PROFILE_INVALID"
	ProfileUnsupported Code = "CHAT_MODEL_PROFILE_UNSUPPORTED"
	ProfileAmbiguous   Code = "CHAT_MODEL_PROFILE_AMBIGUOUS"
	EffortUnsupported  Code = "CHAT_MODEL_EFFORT_UNSUPPORTED"
	ModeMismatch       Code = "CHAT_MODEL_MODE_MISMATCH"
	DigestUnavailable  Code = "CHAT_MODEL_DIGEST_UNAVAILABLE"
)

// Resolve performs no host IO, crypto, clock read or provider effect. The
// digester is called once, only after selection validation, with exact canonical
// taskPolicyIdentity bytes. Inputs must not be concurrently mutated during the
// call. The returned value retains no input maps, slices or pointers.
func Resolve(digests client.IntentDigester, policy client.ModelPolicy, requested client.ModelRequest, profiles []client.BrowserModelProfile, accountID string) (*client.ModelSelectionCapture, error) {
	if !validPolicy(policy) {
		return nil, ConfigInvalid
	}
	if !optional(requested.Harness, taskName) || !optional(requested.Model, taskName) || !optional(requested.Effort, effortName) || !optional(requested.RequestedMode, requestedMode) || !opaque.Valid(accountID) {
		return nil, RequestInvalid
	}
	executor := fallback(requested.Harness, policy.DefaultHarness)
	harness, exists := policy.Harnesses[executor]
	if !exists {
		return nil, HarnessMissing
	}
	// Validate supplied compiled metadata, including unrelated rows and unique
	// translation IDs. A malformed row must not make order influence selection.
	ids := make(map[string]bool, len(profiles))
	supported := false
	for _, p := range profiles {
		if !validProfile(p) {
			return nil, ProfileInvalid
		}
		if ids[p.ID] {
			return nil, ProfileAmbiguous
		}
		ids[p.ID] = true
		supported = supported || p.Executor == executor
	}
	if !supported {
		return nil, HarnessUnsupported
	}
	alias := fallback(requested.Model, harness.DefaultModel)
	model, exists := harness.Models[alias]
	if !exists {
		return nil, ModelMissing
	}
	var selected *client.BrowserModelProfile
	for n := range profiles {
		p := &profiles[n]
		if p.Executor == executor && p.RuntimeModel == model.Model {
			if selected != nil {
				return nil, ProfileAmbiguous
			}
			selected = p
		}
	}
	if selected == nil || selected.Required.Connector {
		return nil, ProfileUnsupported
	}
	p := *selected
	if requested.RequestedMode != nil && *requested.RequestedMode != p.Mode {
		return nil, ModeMismatch
	}
	inputEffort := requested.Effort
	if inputEffort == nil {
		inputEffort = model.DefaultEffort
	}
	effort := p.DefaultEffort
	if inputEffort != nil {
		effort = ""
		for _, pair := range p.Efforts {
			if pair.Requested == *inputEffort {
				effort = pair.Resolved
				break
			}
		}
	}
	if effort == "" {
		return nil, EffortUnsupported
	}
	selection := domainselection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: strings.Clone(accountID), ModelID: strings.Clone(p.ModelID), Effort: strings.Clone(effort), Mode: strings.Clone(p.Mode)}
	if !selection.Valid() || !p.Required.Valid(selection) {
		return nil, ProfileInvalid
	}
	if digests == nil {
		return nil, DigestUnavailable
	}
	identity, err := domainselection.CanonicalTaskPolicy(taskPolicy(policy))
	if err != nil {
		return nil, ConfigInvalid
	}
	resolution := domainselection.ModelResolution{RequestedAlias: strings.Clone(alias), RequestedExecutor: strings.Clone(executor), RequestedEffort: strings.Clone(fallback(requested.Effort, "")), RequestedMode: strings.Clone(fallback(requested.RequestedMode, "")), Resolved: selection, TranslationID: strings.Clone(p.ID)}
	digest, err := digests.Digest(identity)
	if err != nil {
		return nil, DigestUnavailable
	}
	resolution.ConfigSHA256 = strings.Clone(digest)
	if !resolution.Valid(selection) {
		return nil, DigestUnavailable
	}
	return &client.ModelSelectionCapture{Selection: selection, Resolution: resolution, Required: p.Required}, nil
}

func validPolicy(p client.ModelPolicy) bool {
	if !taskName(p.DefaultHarness) || len(p.Harnesses) < 1 || len(p.Harnesses) > 16 {
		return false
	}
	if _, exists := p.Harnesses[p.DefaultHarness]; !exists {
		return false
	}
	for name, harness := range p.Harnesses {
		if !taskName(name) || !taskName(harness.DefaultModel) || len(harness.Models) < 1 || len(harness.Models) > 64 {
			return false
		}
		if _, exists := harness.Models[harness.DefaultModel]; !exists {
			return false
		}
		for alias, model := range harness.Models {
			if !taskName(alias) || !runtimeModel(model.Model) || !optional(model.DefaultEffort, effortName) {
				return false
			}
		}
	}
	return true
}

func validProfile(p client.BrowserModelProfile) bool {
	if !opaque.Valid(p.ID) || !taskName(p.Executor) || !runtimeModel(p.RuntimeModel) || !opaque.Valid(p.ModelID) || !profileMode(p.Mode) || !p.Required.Model || p.Required.Mode != (p.Mode != "") || len(p.Efforts) == 0 {
		return false
	}
	names := make(map[string]bool, len(p.Efforts))
	defaultSupported := p.DefaultEffort == ""
	for _, pair := range p.Efforts {
		if !effortName(pair.Requested) || !effortName(pair.Resolved) || names[pair.Requested] {
			return false
		}
		names[pair.Requested] = true
		defaultSupported = defaultSupported || pair.Resolved == p.DefaultEffort
	}
	return defaultSupported
}

// taskPolicy is the configured policy as its canonical identity binds it.
func taskPolicy(p client.ModelPolicy) domainselection.TaskPolicy {
	harnesses := make(map[string]domainselection.TaskHarness, len(p.Harnesses))
	for name, h := range p.Harnesses {
		models := make(map[string]domainselection.TaskModel, len(h.Models))
		for alias, m := range h.Models {
			models[alias] = domainselection.TaskModel(m)
		}
		harnesses[name] = domainselection.TaskHarness{DefaultModel: h.DefaultModel, Models: models}
	}
	return domainselection.TaskPolicy{DefaultHarness: p.DefaultHarness, Harnesses: harnesses}
}

func optional(value *string, valid func(string) bool) bool { return value == nil || valid(*value) }
func fallback(value *string, otherwise string) string {
	if value != nil {
		return *value
	}
	return otherwise
}
func lowerDigit(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }
func taskName(s string) bool {
	if len(s) < 1 || len(s) > 80 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for n := 1; n < len(s); n++ {
		if lowerDigit(s[n]) {
			continue
		}
		if (s[n] != '-' && s[n] != '_' && s[n] != '.') || n+1 == len(s) || !lowerDigit(s[n+1]) {
			return false
		}
	}
	return true
}
func effortName(s string) bool {
	if len(s) < 1 || len(s) > 40 {
		return false
	}
	for n := range len(s) {
		c := s[n]
		if !lowerDigit(c) && !(c >= 'A' && c <= 'Z') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}
func runtimeModel(s string) bool {
	if len(s) < 1 || len(s) > 120 {
		return false
	}
	for n := range len(s) {
		c := s[n]
		if !lowerDigit(c) && !(c >= 'A' && c <= 'Z') && c != '_' && c != '-' && c != '.' && c != '/' {
			return false
		}
	}
	return true
}
func profileMode(s string) bool   { return s == "" || requestedMode(s) }
func requestedMode(s string) bool { return s == "standard" || s == "pro" }
