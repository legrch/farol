package update

import (
	"encoding/json"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// Every effect kind has its own closed answer: the shape of its kind, with
// exactly the fields its result carries. A desktop reports a refusal only for a
// failure it knows had no effect, and anything else is lost. A code outside the
// closed list is lost as well, never a refusal. No answer is expired: only the
// service abandons an effect.

// decodeAnswer reads the body of an answer to an effect of this kind. It is
// false for a body that is not one of the kind's answers.
func decodeAnswer(kind rules.EffectKind, raw json.RawMessage) (rules.Answer, bool) {
	switch kind {
	case rules.Publish:
		return publication(raw)
	case rules.Retain, rules.SkipBuild, rules.DeferBuild, rules.MarkSeen, rules.ResolveFailure:
		return acknowledgement(raw)
	case rules.RecoverRetained:
		return recovery(raw)
	case rules.Discover:
		return discovery(raw)
	case rules.Transfer, rules.Import:
		return staging(raw)
	case rules.Apply, rules.ApplyQuitting:
		return handoff(raw)
	case rules.DescribeNotice:
		return notice(raw)
	case rules.ReadAutomatic, rules.ReadQuitPreference:
		return choice(raw, rules.PreferenceBlocked)
	case rules.WriteAutomatic, rules.WriteQuitPreference:
		return choice(raw, rules.PreferenceRefused)
	}
	return nil, false
}

func read(shape string, raw json.RawMessage, value any) bool {
	return ipc.ValidateJSON(raw) == nil && wire.Validate(shape, raw) == nil && json.Unmarshal(raw, value) == nil
}

// lost is a body that says lost and nothing else.
func lost(result string, others bool) (rules.Answer, bool) {
	return rules.Lost{}, result == "lost" && !others
}

// done is a body that says done and nothing else, or lost.
func done(result string, others bool) (rules.Answer, bool) {
	if result == "done" {
		return rules.Done{}, !others
	}
	return lost(result, others)
}

var requirements = map[string]rules.Requirement{
	"required": rules.Required, "not-required": rules.NotRequired, "unstated": rules.Unstated,
}

// refusal is a refused body, which names its code and what it says about
// recovery. Of a search or a download it may name when to ask again.
func refusal(code, recovery, retryAt *string, others bool) (rules.Answer, bool) {
	end := envelope.Uint(value(retryAt))
	if code == nil || recovery == nil || end > maximumBytes || others {
		return nil, false
	}
	if !rules.Refusable(*code) {
		return rules.Lost{}, true
	}
	return rules.Refused{Code: *code, Recovery: requirements[*recovery], RetryAt: int64(end)}, true
}

func publication(raw json.RawMessage) (rules.Answer, bool) {
	var body wire.ReleaseUpdatePublishAnswer
	if !read("ReleaseUpdatePublishAnswer", raw, &body) {
		return nil, false
	}
	return done(body.Result, false)
}

func acknowledgement(raw json.RawMessage) (rules.Answer, bool) {
	var body wire.ReleaseUpdateDoneAnswer
	if !read("ReleaseUpdateDoneAnswer", raw, &body) {
		return nil, false
	}
	if body.Result == "refused" {
		return refusal(body.Code, body.Recovery, nil, false)
	}
	return done(body.Result, body.Code != nil || body.Recovery != nil)
}

func recovery(raw json.RawMessage) (rules.Answer, bool) {
	var body wire.ReleaseUpdateRecoverAnswer
	if !read("ReleaseUpdateRecoverAnswer", raw, &body) {
		return nil, false
	}
	said := body.Code != nil || body.Recovery != nil
	switch {
	case body.Result == "refused":
		return refusal(body.Code, body.Recovery, nil, body.Restored != nil)
	case body.Result == "restored" && body.Restored != nil && !said:
		out := rules.Restored{}
		if body.Restored.Package != nil {
			out.Retained, out.Package = true, admitted(*body.Restored.Package)
		}
		if by := body.Restored.BlockedBy; by != nil {
			if !out.Retained || !rules.Refusable(*by) {
				return nil, false
			}
			out.BlockedBy = *by
		}
		return out, true
	}
	return lost(body.Result, said || body.Restored != nil)
}

func discovery(raw json.RawMessage) (rules.Answer, bool) {
	var body wire.ReleaseUpdateDiscoverAnswer
	if !read("ReleaseUpdateDiscoverAnswer", raw, &body) {
		return nil, false
	}
	// Only a refusal names when to ask again.
	said := body.Code != nil || body.Recovery != nil || body.RetryAt != nil
	switch {
	case body.Result == "refused":
		return refusal(body.Code, body.Recovery, body.RetryAt, body.Found != nil)
	case body.Result == "found" && body.Found != nil && !said:
		return found(*body.Found)
	}
	return lost(body.Result, said || body.Found != nil)
}

// found names the build it found, and nothing when it found none. Choices that
// were not read name nothing either.
func found(body wire.ReleaseUpdateFound) (rules.Answer, bool) {
	named := body.Version != nil && body.BuildId != nil
	unnamed := body.Version == nil && body.BuildId == nil && body.Notes == nil
	chosen := body.Choices.SkippedVersion != nil || body.Choices.DeferredVersion != nil
	if body.Available && !named || !body.Available && !unnamed || !body.Choices.Read && chosen {
		return nil, false
	}
	return rules.Found{
		Available: body.Available, Version: value(body.Version), BuildID: value(body.BuildId),
		Notes: value(body.Notes), DeclinedBuildID: value(body.DeclinedBuildId),
		Choices: rules.Choices{
			Read: body.Choices.Read, SkippedVersion: value(body.Choices.SkippedVersion),
			DeferredVersion: value(body.Choices.DeferredVersion),
		},
	}, true
}

func staging(raw json.RawMessage) (rules.Answer, bool) {
	var body wire.ReleaseUpdateStageAnswer
	if !read("ReleaseUpdateStageAnswer", raw, &body) {
		return nil, false
	}
	said := body.Code != nil || body.Recovery != nil || body.RetryAt != nil
	switch {
	case body.Result == "refused":
		return refusal(body.Code, body.Recovery, body.RetryAt, body.Package != nil)
	case body.Result == "staged" && body.Package != nil && !said:
		return rules.Staged{Package: admitted(*body.Package)}, true
	}
	return lost(body.Result, said || body.Package != nil)
}

func handoff(raw json.RawMessage) (rules.Answer, bool) {
	var body wire.ReleaseUpdateHandoffAnswer
	if !read("ReleaseUpdateHandoffAnswer", raw, &body) {
		return nil, false
	}
	switch {
	case body.Result == "accepted":
		return rules.Handoff{Status: rules.Accepted}, body.Code == nil
	case body.Result == "lost":
		return lost(body.Result, body.Code != nil)
	case body.Code == nil:
		return nil, false
	case !rules.Refusable(*body.Code):
		return rules.Lost{}, true
	}
	return rules.Handoff{Status: rules.HandoffStatus(body.Result), Code: *body.Code}, true
}

func notice(raw json.RawMessage) (rules.Answer, bool) {
	var body wire.ReleaseUpdateNoticeAnswer
	if !read("ReleaseUpdateNoticeAnswer", raw, &body) {
		return nil, false
	}
	switch {
	case body.Result != "notice" || body.Notice == nil:
		return lost(body.Result, body.Notice != nil)
	case body.Notice.BlockedBy != nil && !rules.Refusable(*body.Notice.BlockedBy):
		return rules.Lost{}, true
	}
	return rules.Notice{Key: body.Notice.Key, Seen: body.Notice.Seen, BlockedBy: value(body.Notice.BlockedBy)}, true
}

// choice reads a preference. fenced is the status only its kind of effect can
// give beside confirmed and unknown: a read is blocked, a write is refused.
func choice(raw json.RawMessage, fenced rules.PreferenceStatus) (rules.Answer, bool) {
	var body wire.ReleaseUpdatePreferenceAnswer
	if !read("ReleaseUpdatePreferenceAnswer", raw, &body) {
		return nil, false
	}
	status := rules.PreferenceStatus(body.Result)
	out := rules.Preference{
		Status: status, Enabled: body.Enabled != nil && *body.Enabled,
		Scope: rules.Scope(value(body.Scope)), Code: value(body.Code),
	}
	switch {
	case status == rules.Confirmed:
		return out, body.Enabled != nil && body.Code == nil
	case status != fenced && status != rules.PreferenceUnknown:
		return lost(body.Result, body.Enabled != nil || body.Scope != nil || body.Code != nil)
	case body.Code == nil:
		return nil, false
	case !rules.Refusable(*body.Code):
		return rules.Lost{}, true
	}
	return out, true
}
