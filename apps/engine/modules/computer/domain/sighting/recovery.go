package sighting

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// RecoverObservation compares the time of the result, never the time of
// redelivery. A live check wins a tie. Older documents dated only verification.
func RecoverObservation(state, code, partition, build, at string) settings.Change {
	return func(d *document.Object) (*document.Object, error) {
		if !document.CanonicalTime(at) {
			return nil, domain.ErrSettingsInput
		}
		if d.Text("setup.chatgpt.observedAt") >= at || d.Text("setup.chatgpt.verified.verifiedAt") >= at {
			return d, nil
		}
		seen := recovered(state, code)
		if seen.State == "authenticated" {
			switch partition {
			case "persist:farol-app-chatgpt", "persist:farol-dev-chatgpt", "persist:farol-owner-preview-chatgpt":
			default:
				return nil, domain.ErrSettingsInput
			}
			if build == "" {
				return nil, domain.ErrSettingsInput
			}
			seen.Profile = "chatgpt.app-partition/1"
			seen.RuntimeGeneration = partition + ":" + build
			seen.BuildID = build
		}
		return Observe(seen, at, false)(d)
	}
}

func recovered(state, code string) Sighting {
	switch state {
	case "completed":
		return Sighting{
			State:    "authenticated",
			Protocol: "chatgpt-page-task-recovery/1",
		}
	case "not_authenticated":
		return Sighting{State: "signed_out"}
	case "outcome_unknown":
		return Sighting{State: "outcome_unknown"}
	}
	switch code {
	case "CHATGPT_APP_SELECTION_MISSING", "CHATGPT_APP_SELECTION_AMBIGUOUS", "CHATGPT_APP_SELECTION_CONFLICT", "CHATGPT_APP_SELECTION_LOST", "CHATGPT_COMPOSER_DRAFT_PRESENT":
		return Sighting{
			State:    "authenticated",
			Protocol: "chatgpt-page-app-binding-block/1",
		}
	case "CHATGPT_PAGE_UNREACHABLE":
		return Sighting{State: "unreachable"}
	default:
		return Sighting{State: "unsupported"}
	}
}
