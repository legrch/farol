package document

import "math"

// The inputs of the changes of config.json, as the desktop's boundary has
// always read them: a closed object per kind, with its limits.

// Input reads the input of one kind of change and answers it trimmed and
// completed as the change takes it. A kind without a schema of its own answers
// the object as it came: the rule that reads it is closed over its fields.
func Input(kind string, value any) (*Object, error) {
	shape, listed := inputs[kind]
	if !listed {
		object, ok := value.(*Object)
		if !ok {
			return nil, ErrShape
		}
		return object, nil
	}
	out, _, ok := shape(value, true)
	if !ok {
		return nil, ErrShape
	}
	return out.(*Object), nil
}

// integer is what Number.isSafeInteger accepts.
func integer() check {
	return is(func(v any) bool {
		n, ok := v.(float64)
		return ok && math.Abs(n) <= maximumInteger && n == math.Trunc(n)
	})
}

func anyText() check { return text(func(string) bool { return true }) }

var commandsChoice = oneOf("none", "verification", "workspace")

// chatGptSighting is one observation of the signed-in browser.
var chatGptSighting = either(
	strict(nil, field{"state", exactly("authenticated")}, field{"profile", sized(1, 160)},
		field{"runtimeGeneration", sized(1, 160)}, field{"buildId", digest}, field{"protocol", sized(1, 160)}),
	strict(nil, field{"state", oneOf("signed_out", "unreachable", "unsupported", "outcome_unknown")}),
)

// pageReading says which document of the ChatGPT page was read, and when among
// its reads.
var pageReading = strict(nil, field{"documentGeneration", integer()}, field{"sequence", integer()})

// signInSeen is the sign-in as the desktop sees it at a Finish, beside the check
// the owner made in setup.
var signInSeen = strict(nil, field{"state", oneOf("authenticated", "signed_out", "unknown")},
	field{"binding", nullable(pageReading)},
	field{"check", nullable(strict(nil, field{"buildId", digest}, field{"binding", pageReading}))})

// hostSource binds the reported Task source to the reported host.
func hostSource(host *Object) bool {
	source := host.At("taskSource")
	if source == nil {
		return true
	}
	for _, key := range []string{"handoff", "followup"} {
		witness := source.At(key)
		if witness.Text("executablePath") != host.Text("executablePath") ||
			witness.Text("executableSha256") != host.Text("executableSha256") ||
			witness.Text("baseSchemaSha256") != host.Text("schemaSha256") {
			return false
		}
	}
	return source.Text("handoff.status") != "supported" || source.Text("handoff.contract.version") == host.Text("version")
}

// controlWitness is the proof of one further control of a host. It travels to
// the publications and no saved form has a place for it.
func controlWitness(kind string) check {
	return strict(nil, field{"kind", exactly(kind)}, field{"protocol", exactly("codex-app-server/v2")},
		field{"baseSchemaSha256", digest}, field{"schemaSha256", digest})
}

var inputs = map[string]check{
	"add": strict(nil, field{"id", anyText()}, field{"home", anyText()}, field{"root", anyText()},
		field{"label", trimmed(1, 120)}, field{"access", oneOf("read", "write")},
		field{"rootIdentity", optional(rootIdentity)}),
	"rename":   strict(nil, field{"name", trimmed(1, 80)}),
	"exclude":  strict(nil, field{"workspaceId", anyText()}, field{"excludedPaths", array(32, anyText())}),
	"commands": strict(nil, field{"commands", commandsChoice}),
	"policy":   strict(nil, field{"filePolicy", oneOf("", "approved-roots-v1")}),
	"check": strict(nil, field{"workspaceId", anyText()}, field{"expectedGeneration", integer()},
		field{"buildId", digest}, field{"checkId", optional(identifier)}, field{"rootIdentity", rootIdentity},
		field{"success", boolean()}, field{"writableByOthers", optional(exactly(true))}, field{"at", anyText()}),
	"bind": strict(nil, field{"workspaceId", anyText()}, field{"expectedRevision", integer()},
		field{"expectedRoot", anyText()}, field{"rootIdentity", rootIdentity}),
	"verify": strict(nil, field{"workspaceId", anyText()}, field{"profile", sized(1, 160)},
		field{"runtimeGeneration", sized(1, 160)}, field{"buildId", digest}, field{"protocol", sized(1, 160)},
		field{"checkId", optional(identifier)}, field{"checkedAt", anyText()}, field{"verifiedAt", anyText()},
		field{"rootIdentity", rootIdentity}, field{"writableByOthers", optional(exactly(true))},
		field{"expectedGeneration", optional(integer())}, field{"expectedRoot", optional(anyText())},
		field{"gitMetadata", optional(nullable(strict(nil, field{"gitDirectory", absolute}, field{"commonDirectory", absolute})))}),

	"selectClient": strict(nil, field{"executablePath", anyText()}, field{"executableSha256", digest},
		field{"version", version}, field{"protocol", exactly("openai-tunnel-client/v1")}),
	"selectTunnel": strict(nil, field{"tunnelId", tunnelID}),
	"completeCredential": strict(nil, field{"tunnelId", tunnelID}, field{"generation", integer()},
		field{"revision", optional(integer())}),
	"releaseCredential": strict(nil, field{"generation", integer()}, field{"revision", integer()}),
	"selectApp": strict(nil, field{"name", matching(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$`)},
		field{"tunnelId", tunnelID}, field{"connectorGeneration", positive()}),
	"recordCredential": strict(nil, field{"credential", oneOf("missing", "stored")}),
	"observeRuntime": strict(nil, field{"state", oneOf("ready", "unreachable", "outcome_unknown")},
		field{"runtimeGeneration", digest}, field{"computerGeneration", positive()}, field{"buildId", digest}),
	"prepareChallenge": strict(nil, field{"challenge", identifier}, field{"runtimeGeneration", digest},
		field{"computerGeneration", positive()}, field{"buildId", digest}),
	"attach": strict(nil, field{"workspaceId", nullable(identifier)}, field{"runtimeGeneration", digest},
		field{"computerGeneration", positive()}, field{"buildId", digest},
		field{"challengeSha256", digest}, field{"receiptSha256", digest}),

	"general":   strict(nil, generalFields...),
	"visitStep": strict(nil, field{"step", stepID}),
	"journey": strict(nil, field{"currentStep", stepID}, field{"dismissed", boolean()},
		field{"signIn", nullable(signInSeen)}),
	"observeChatGpt": strict(nil, field{"observation", chatGptSighting}, field{"preserve", boolean()}),
	"codexHost": strict(hostSource, field{"executablePath", anyText()}, field{"executableSha256", digest},
		field{"version", version}, field{"protocol", exactly("codex-app-server/v2")},
		field{"schemaSha256", digest}, field{"buildId", digest},
		field{"taskSource", otherwise(null, nullable(taskEvidence))},
		field{"taskControls", optional(strict(nil,
			field{"messageLacking", optional(exactly(true))},
			field{"message", optional(controlWitness("codex-message-schema/v1"))},
			field{"interrupt", optional(controlWitness("codex-interrupt-schema/v1"))}))},
		field{"selectedPath", optional(anyText())}, field{"missingPath", optional(anyText())}),
	"codexHostFailure": strict(nil, field{"failure", oneOf("unreachable", "unsupported")}, field{"version", optional(version)},
		field{"selectedPath", optional(anyText())}, field{"canonicalPath", optional(anyText())}),
	"codexLive": strict(nil, field{"model", exactly("gpt-6-astra")}, field{"executableSha256", digest},
		field{"schemaSha256", digest}, field{"buildId", digest}),
	"codexLiveFailure":  strict(nil, field{"failure", oneOf("failed", "model_unavailable", "outcome_unknown")}),
	"codexAgentFailure": strict(nil, field{"failure", oneOf("failed", "running", "outcome_unknown", "workspace_not_verified")}),
	"codexAgent":        strict(nil, agentFields...),
	"clearCodexHost":    strict(nil),
	"keep":              strict(nil),
	"clearCodexRoute":   strict(nil),
	"codexRoute":        taskRoute,
}
