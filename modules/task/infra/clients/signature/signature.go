// Package signature asks the platform who signed a file.
package signature

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/domain/codex"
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
// the requirement, and which team it names.
func (c Codesign) Inspect(ctx context.Context, path string) codex.Inspection {
	ask := func(arguments ...string) (string, bool) {
		bounded, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		output, ok := c.run(bounded, append(arguments, path))
		return output, ok && bounded.Err() == nil
	}
	var inspection codex.Inspection
	_, inspection.Verified = ask("--verify", "--strict")
	_, inspection.Trusted = ask("--verify", "--strict", "-R="+requirement)
	if output, ok := ask("-dv", "--verbose=2"); ok {
		if match := teamLine.FindStringSubmatch(output); match != nil {
			if team := strings.TrimSpace(match[1]); team != "not set" {
				inspection.Team = team
			}
		}
	}
	return inspection
}
