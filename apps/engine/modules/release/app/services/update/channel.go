package update

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type LoseCommand struct{}
type LoseResult struct{}

// Lose ends the desktop channel. Every outstanding effect is answered, oldest
// first: a taken one may have happened, and a write among them may still land;
// one still queued certainly never left. Answers can issue further effects,
// which never leave either. New work is refused from then on.
func (s *Service) Lose(context.Context, LoseCommand) (*LoseResult, error) {
	now := s.read()
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.lost {
		return &LoseResult{}, nil
	}
	s.lost = true
	for len(s.issued) > 0 {
		effect := s.oldest()
		held := s.issued[effect]
		// The rules accept an abandoned answer only for a write.
		first := rules.Answer(rules.Expired{})
		if !held.taken {
			first = unsent(held.kind)
		}
		// Every effect can be lost, so the loop always moves on.
		if s.reduce(now, rules.Reply{Effect: effect, Answer: first}) != rules.Applied {
			s.reduce(now, rules.Reply{Effect: effect, Answer: rules.Lost{}})
		}
	}
	s.outbox = nil
	wake(s.ready)
	return &LoseResult{}, nil
}

// Lose ends the channel of the updater, and admits no further open, also when none
// came yet.
func (l *Lifetime) Lose(ctx context.Context, command LoseCommand) (*LoseResult, error) {
	l.mu.lock()
	l.lost = true
	service := l.service
	l.mu.unlock()
	if service == nil {
		return &LoseResult{}, nil
	}
	return service.Lose(ctx, command)
}

// oldest is the outstanding effect issued first. The caller holds the gate.
func (s *Service) oldest() uint64 {
	var oldest uint64
	for effect := range s.issued {
		if oldest == 0 || effect < oldest {
			oldest = effect
		}
	}
	return oldest
}

// The codes of an effect that never left. They are existing codes that say no
// effect happened.
const (
	interrupted          = "UPDATE_INTERRUPTED"
	helperNotStarted     = "UPDATE_HELPER_NOT_STARTED"
	quitOwnerUnavailable = "UPDATE_QUIT_OWNER_UNAVAILABLE"
	importUnavailable    = "UPDATE_LOCAL_IMPORT_UNAVAILABLE"
	recoveryUnavailable  = "UPDATE_RECOVERY_UNAVAILABLE"
	automaticUnavailable = "UPDATE_AUTOMATIC_PREFERENCE_UNAVAILABLE"
	onQuitUnavailable    = "UPDATE_QUIT_PREFERENCE_UNAVAILABLE"
	helperUnkept         = "UPDATE_HELPER_LIFETIME_UNAVAILABLE"
)

// unsent is the answer of the rules that says an effect of this kind did not
// happen, with recovery where an earlier effect of its chain left something for
// it to finish. A publication has no refusal: answering it as done keeps a confirmed
// result, where a lost one would turn it into an unknown outcome.
func unsent(kind rules.EffectKind) rules.Answer {
	refused := rules.Refused{Code: interrupted, Recovery: rules.NotRequired}
	switch kind {
	case rules.Publish:
		return rules.Done{}
	case rules.RecoverRetained:
		// Nothing was observed, so whatever is retained still needs recovery.
		return rules.Refused{Code: recoveryUnavailable, Recovery: rules.Required}
	case rules.Retain:
		// Staging already left its intent and files, and only retention cleans
		// them up.
		refused.Recovery = rules.Required
	case rules.Import:
		refused.Code = importUnavailable
	case rules.Apply:
		return rules.Handoff{Status: rules.Blocked, Code: helperNotStarted}
	case rules.ApplyQuitting:
		return rules.Handoff{Status: rules.Blocked, Code: quitOwnerUnavailable}
	case rules.DescribeNotice:
		return rules.Notice{Key: "unconfirmed", BlockedBy: interrupted}
	case rules.ReadAutomatic:
		return rules.Preference{Status: rules.PreferenceBlocked, Code: automaticUnavailable}
	case rules.ReadQuitPreference:
		return rules.Preference{Status: rules.PreferenceBlocked, Code: onQuitUnavailable}
	case rules.WriteAutomatic:
		return rules.Preference{Status: rules.PreferenceRefused, Code: automaticUnavailable}
	case rules.WriteQuitPreference:
		return rules.Preference{Status: rules.PreferenceRefused, Code: onQuitUnavailable}
	}
	return refused
}
