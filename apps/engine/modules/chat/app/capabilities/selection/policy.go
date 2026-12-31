// Package selection resolves existing settings.tasks through an explicitly
// supported compiled browser route. It owns no settings, registry or executor.
package selection

import (
	"strings"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

type code string

func (c code) Error() string {
	return string(c)
}

const (
	configInvalid      code = "CHAT_MODEL_CONFIG_INVALID"
	requestInvalid     code = "CHAT_MODEL_REQUEST_INVALID"
	harnessMissing     code = "CHAT_MODEL_HARNESS_MISSING"
	harnessUnsupported code = "CHAT_MODEL_HARNESS_UNSUPPORTED"
	modelMissing       code = "CHAT_MODEL_MISSING"
	profileInvalid     code = "CHAT_MODEL_PROFILE_INVALID"
	profileUnsupported code = "CHAT_MODEL_PROFILE_UNSUPPORTED"
	profileAmbiguous   code = "CHAT_MODEL_PROFILE_AMBIGUOUS"
	effortUnsupported  code = "CHAT_MODEL_EFFORT_UNSUPPORTED"
	modeMismatch       code = "CHAT_MODEL_MODE_MISMATCH"
	digestUnavailable  code = "CHAT_MODEL_DIGEST_UNAVAILABLE"
)

// resolve performs no host IO, crypto, clock read or provider effect. The
// digester is called once, only after selection validation, with exact canonical
// taskPolicyIdentity bytes. Inputs must not be concurrently mutated during the
// call. The returned value retains no input maps, slices or pointers.
func resolve(digests client.IntentDigester, policy domainselection.TaskPolicy, requested domainselection.ModelRequest, profiles []domainselection.BrowserProfile, accountID string) (*domainselection.Capture, error) {
	if !validPolicy(policy) {
		return nil, configInvalid
	}
	if !optional(requested.Harness, taskName) || !optional(requested.Model, taskName) || !optional(requested.Effort, effortName) || !optional(requested.RequestedMode, requestedMode) || !opaque.Valid(accountID) {
		return nil, requestInvalid
	}
	executor := fallback(requested.Harness, policy.DefaultHarness)
	harness, exists := policy.Harnesses[executor]
	if !exists {
		return nil, harnessMissing
	}
	// Validate supplied compiled metadata, including unrelated rows and unique
	// translation IDs. A malformed row must not make order influence selection.
	ids := make(map[string]bool, len(profiles))
	supported := false
	for _, p := range profiles {
		if !validProfile(p) {
			return nil, profileInvalid
		}
		if ids[p.ID] {
			return nil, profileAmbiguous
		}
		ids[p.ID] = true
		supported = supported || p.Executor == executor
	}
	if !supported {
		return nil, harnessUnsupported
	}
	alias := fallback(requested.Model, harness.DefaultModel)
	model, exists := harness.Models[alias]
	if !exists {
		return nil, modelMissing
	}
	var selected *domainselection.BrowserProfile
	for n := range profiles {
		p := &profiles[n]
		if p.Executor == executor && p.RuntimeModel == model.Model {
			if selected != nil {
				return nil, profileAmbiguous
			}
			selected = p
		}
	}
	if selected == nil || selected.Required.Connector {
		return nil, profileUnsupported
	}
	p := *selected
	if requested.RequestedMode != nil && *requested.RequestedMode != p.Mode {
		return nil, modeMismatch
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
		return nil, effortUnsupported
	}
	selection := domainselection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: strings.Clone(accountID), ModelID: strings.Clone(p.ModelID), Effort: strings.Clone(effort), Mode: strings.Clone(p.Mode)}
	if !selection.Valid() || !p.Required.Valid(selection) {
		return nil, profileInvalid
	}
	if digests == nil {
		return nil, digestUnavailable
	}
	identity, err := domainselection.CanonicalTaskPolicy(policy)
	if err != nil {
		return nil, configInvalid
	}
	resolution := domainselection.ModelResolution{RequestedAlias: strings.Clone(alias), RequestedExecutor: strings.Clone(executor), RequestedEffort: strings.Clone(fallback(requested.Effort, "")), RequestedMode: strings.Clone(fallback(requested.RequestedMode, "")), Resolved: selection, TranslationID: strings.Clone(p.ID)}
	digest, err := digests.Digest(identity)
	if err != nil {
		return nil, digestUnavailable
	}
	resolution.ConfigSHA256 = strings.Clone(digest)
	if !resolution.Valid(selection) {
		return nil, digestUnavailable
	}
	return &domainselection.Capture{Selection: selection, Resolution: resolution, Required: p.Required}, nil
}

func validPolicy(p domainselection.TaskPolicy) bool {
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

func validProfile(p domainselection.BrowserProfile) bool {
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

func optional(value *string, valid func(string) bool) bool {
	return value == nil || valid(*value)
}

func fallback(value *string, otherwise string) string {
	if value != nil {
		return *value
	}
	return otherwise
}

func lowerDigit(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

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

func profileMode(s string) bool {
	return s == "" || requestedMode(s)
}

func requestedMode(s string) bool {
	return s == "standard" || s == "pro"
}
