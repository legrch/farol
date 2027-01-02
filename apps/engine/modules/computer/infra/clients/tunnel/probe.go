//go:build unix

package tunnel

import (
	"bytes"
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/process"
)

// The check of a picked file: it is run only for its version and help texts,
// with no profile, key or home.

const probeCommandTimeout = 5 * time.Second

// longestVersion is what an answer and the saved settings hold of a version. A
// longer one is refused here: the end of a probe that no answer can carry is lost.
const longestVersion = 256

// probePath lets a script client find its interpreter where installers put it.
const probePath = "/opt/homebrew/bin:/usr/local/bin:" + executable.SafePath

var (
	errProbeFailed  = failure.New(failure.Refused, "TUNNEL_CLIENT_PROBE_FAILED")
	errIncompatible = failure.New(failure.Refused, "TUNNEL_CLIENT_INCOMPATIBLE")
)

const semver = `[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?(?:\+[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?`

var versionText = regexp.MustCompile(`^(?:tunnel-client version )?(` + semver + `)(?: \(git sha: ([0-9a-f]{7,64})\))?$`)

// surfaces are the help texts that must name the flags the connector passes.
// `help doctor` is prose in the reviewed client; the subcommand's own help is
// the surface that lists its flags.
var surfaces = []struct {
	arguments []string
	flags     []string
}{
	{[]string{"help", "init"}, []string{"--profile", "--profile-dir", "--tunnel-id", "--control-plane-api-key-ref", "--health-listen-addr", "--mcp-command"}},
	{[]string{"doctor", "--help"}, []string{"--profile", "--profile-dir", "--json", "--explain"}},
	{[]string{"help", "run"}, []string{"--profile", "--profile-dir", "--health.listen-addr", "--health.url-file", "--pid.file"}},
}

// Probe verifies the picked file and asks it what it is. It returns the
// canonical file and digest the answers came from.
func (s *Client) Probe(ctx context.Context, selected tunnel.Selection) (*tunnel.Probed, error) {
	if !executable.Absolute(selected.Path) {
		return nil, executable.ErrSelectionInvalid
	}
	canonical, digest, err := executable.Pin(selected.Path)
	if err != nil {
		return nil, err
	}
	if !utf8.ValidString(canonical) {
		return nil, executable.ErrSelectionInvalid
	}
	if expected := selected.Expected; expected != nil && (expected.Path != canonical || expected.SHA256 != digest) {
		return nil, executable.ErrSelectionStale
	}
	ask := func(arguments []string) (string, string, error) {
		var stdout, stderr bytes.Buffer
		_, err := s.system.run(ctx, process.Command{
			Path:      canonical,
			Arguments: arguments,
			Directory: filepath.Dir(canonical),
			Timeout:   probeCommandTimeout,
			Stdout:    &stdout,
			Stderr:    &stderr,
			Environment: []string{
				"PATH=" + filepath.Dir(canonical) + ":" + probePath,
				"NO_COLOR=1", "TERM=dumb", "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8",
			},
		})
		if err != nil {
			return "", "", errProbeFailed
		}
		return stdout.String(), stderr.String(), nil
	}
	stdout, stderr, err := ask([]string{"--version"})
	if err != nil {
		return nil, err
	}
	version := parseVersion(stdout, stderr)
	if version == "" {
		return nil, errIncompatible
	}
	picked := tunnel.Executable{
		Path:   canonical,
		SHA256: digest,
	}
	for _, surface := range surfaces {
		// The answers must all be those of the measured bytes.
		if err := executable.Verify(picked); err != nil {
			return nil, err
		}
		stdout, stderr, err := ask(surface.arguments)
		if err != nil {
			return nil, err
		}
		output := stdout + "\n" + stderr
		for _, flag := range surface.flags {
			if !strings.Contains(output, flag) {
				return nil, errIncompatible
			}
		}
	}
	return &tunnel.Probed{
		Executable: picked,
		Version:    version,
	}, nil
}

// parseVersion reads the one stream that said something; "" refuses.
func parseVersion(stdout, stderr string) string {
	said := []string{}
	for _, stream := range []string{stdout, stderr} {
		if text := strings.TrimSpace(stream); text != "" {
			said = append(said, text)
		}
	}
	if len(said) != 1 {
		return ""
	}
	found := versionText.FindStringSubmatch(said[0])
	if found == nil || len(found[1]) > longestVersion {
		return ""
	}
	if _, build, ok := strings.Cut(found[1], "+"); ok && found[2] != "" && build != found[2] {
		return ""
	}
	return found[1]
}
