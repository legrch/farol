package settings

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Sighting is what the isolated ChatGPT window showed: authenticated,
// signed_out, unreachable, unsupported or outcome_unknown. Only an
// authenticated one carries the rest.
type Sighting struct {
	State             string
	Profile           string
	RuntimeGeneration string
	BuildID           string
	Protocol          string
}

// SightingOf reads one observation as the desktop states it.
func SightingOf(stated *document.Object) (Sighting, error) {
	return as[Sighting](stated)
}

// Observe saves an observation. preserve keeps the step's unknown flag: a
// sign-in window returning cannot settle an unrelated task or write.
func Observe(observed Sighting, now string, preserve bool) Change {
	return func(d *document.Object) (*document.Object, error) {
		unknown := preserve && d.Flag("setup.chatgpt.outcomeUnknown")
		var configured bool
		var reachable string
		var verified, needs, unavailable any
		switch observed.State {
		case "authenticated":
			configured, reachable = true, "reachable"
			verified = verification(observed.Profile, 1, nil, observed.RuntimeGeneration, observed.BuildID, observed.Protocol, now)
		case "signed_out":
			reachable, needs = "reachable", "Sign in to ChatGPT in the isolated Farol window."
		case "unreachable":
			reachable, needs = "unreachable", "Open the isolated ChatGPT window and check network access."
		case "unsupported":
			reachable, unavailable = "reachable", "The ChatGPT page loaded, but this build could not verify its composer."
		case "outcome_unknown":
			configured, reachable, unknown = true, "unknown", true
			needs = "Inspect the isolated ChatGPT window before starting another task."
		default:
			return nil, domain.ErrSettingsInput
		}
		return step(bumped(d), "chatgpt", kv("visited", true), kv("skipped", false), kv("configured", configured),
			kv("reachable", reachable), kv("verified", verified), kv("needsAction", needs),
			kv("unavailable", unavailable), kv("outcomeUnknown", unknown), kv("observedAt", now)), nil
	}
}
