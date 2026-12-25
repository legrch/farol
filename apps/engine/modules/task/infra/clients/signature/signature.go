// Package signature asks the platform who signed a file.
package signature

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

var _ client.Signatures = Codesign{}

// The trust boundary: the signature chains to Apple's own root and the signing
// certificate's unit is OpenAI's team. A plain verify accepts any signer.
const requirement = `anchor apple generic and certificate leaf[subject.OU] = "2DC432GLL2"`

const limit = 5 * time.Second

var teamLine = regexp.MustCompile(`(?m)^TeamIdentifier=(.+)$`)

// Codesign runs the system's signature tool. Each run that does not end with
// success proves nothing.
type Codesign struct {
	run func(ctx context.Context, arguments []string) (string, bool)
}

// Inspect asks three times: whether the signature is intact, whether it matches
// the requirement, and which team it names. A tool that did not answer one in time
// is asked nothing more, and what it said before proves nothing.
func (c Codesign) Inspect(ctx context.Context, path string) codex.Inspection {
	ask := func(arguments ...string) (output string, succeeded, late bool) {
		bounded, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		output, ok := c.run(bounded, append(arguments, path))
		late = bounded.Err() != nil
		return output, ok && !late, late
	}
	var inspection codex.Inspection
	_, verified, late := ask("--verify", "--strict")
	if late {
		return codex.Inspection{Unfinished: true}
	}
	inspection.Verified = verified
	if _, inspection.Trusted, late = ask("--verify", "--strict", "-R="+requirement); late {
		return codex.Inspection{Unfinished: true}
	}
	output, ok, late := ask("-dv", "--verbose=2")
	if late {
		return codex.Inspection{Unfinished: true}
	}
	if ok {
		if match := teamLine.FindStringSubmatch(output); match != nil {
			if team := strings.TrimSpace(match[1]); team != "not set" {
				inspection.Team = team
			}
		}
	}
	return inspection
}
