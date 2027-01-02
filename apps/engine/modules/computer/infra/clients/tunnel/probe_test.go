//go:build unix

package tunnel

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/process"
)

// The version output of the reviewed client: semver first, with its build.
const reviewedVersion = "0.0.14+0f870e50a973fa820d4c409000059e181e8d242b (git sha: 0f870e50a973fa820d4c409000059e181e8d242b)"

// probed is a supervisor over a picked link whose client answers by script.
type probed struct {
	supervisor *Client
	selected   string
	target     string
	digest     string
	asked      [][]string
}

func newProbed(t *testing.T, answer func([]string) (string, string, error)) *probed {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	target := filepath.Join(base, "client-target")
	must(t, os.WriteFile(target, []byte("#!/bin/sh\nexit 0\n"), 0o755))
	p := &probed{
		selected: filepath.Join(base, "tunnel-client"),
		target:   target,
		digest:   digestOf(t, target),
	}
	must(t, os.Symlink(target, p.selected))
	p.supervisor, err = New(Config{
		Root:   filepath.Join(base, "root"),
		Home:   base,
		Temp:   base,
		Anchor: []string{"/anchor"},
	})
	must(t, err)
	p.supervisor.system.run = func(_ context.Context, run process.Command) (bool, error) {
		if run.Path != target || run.Directory != base || run.Timeout != probeCommandTimeout {
			t.Fatalf("command: %+v", run)
		}
		for _, variable := range run.Environment {
			if strings.HasPrefix(variable, "HOME=") || strings.HasPrefix(variable, "TUNNEL_CLIENT_") {
				t.Fatal("a probe was given", variable)
			}
		}
		p.asked = append(p.asked, run.Arguments)
		stdout, stderr, err := answer(run.Arguments)
		run.Stdout.WriteString(stdout)
		run.Stderr.WriteString(stderr)
		return true, err
	}
	return p
}

func reviewed(version string) func([]string) (string, string, error) {
	return func(arguments []string) (string, string, error) {
		if arguments[0] == "--version" {
			return version + "\n", "", nil
		}
		for _, surface := range surfaces {
			if slices.Equal(surface.arguments, arguments) {
				return strings.Join(surface.flags, "\n"), "", nil
			}
		}
		return "Run diagnostics for a tunnel profile.\n", "", nil
	}
}

func TestProbeAsksTheReviewedSurfacesOnce(t *testing.T) {
	for name, version := range map[string]string{
		"bare":    reviewedVersion,
		"labeled": "tunnel-client version " + reviewedVersion,
	} {
		p := newProbed(t, reviewed(version))
		got, err := p.supervisor.Probe(context.Background(), tunnel.Selection{Path: p.selected})
		must(t, err)
		want := tunnel.Probed{Executable: tunnel.Executable{
			Path:   p.target,
			SHA256: p.digest,
		},
			Version: "0.0.14+0f870e50a973fa820d4c409000059e181e8d242b"}
		if *got != want {
			t.Fatal(name, *got)
		}
		asked := [][]string{{"--version"}, {"help", "init"}, {"doctor", "--help"}, {"help", "run"}}
		if !slices.EqualFunc(p.asked, asked, slices.Equal) {
			t.Fatal(name, p.asked)
		}
	}
}

// A file that is replaced while it is asked is not asked again.
func TestProbeAsksNoReplacedFile(t *testing.T) {
	var p *probed
	p = newProbed(t, func(arguments []string) (string, string, error) {
		must(t, os.WriteFile(p.target, []byte("#!/bin/sh\nexit 1\n"), 0o755))
		return reviewed(reviewedVersion)(arguments)
	})
	got, err := p.supervisor.Probe(context.Background(), tunnel.Selection{Path: p.selected})
	if got != nil || !errors.Is(err, executable.ErrSelectionStale) || len(p.asked) != 1 {
		t.Fatal(got, err, p.asked)
	}
}

func TestProbeRefuses(t *testing.T) {
	incompatible := func(output string) func([]string) (string, string, error) {
		return func([]string) (string, string, error) { return output, "", nil }
	}
	for name, c := range map[string]struct {
		answer func([]string) (string, string, error)
		change func(*probed, *tunnel.Selection)
		want   string
		asked  int
	}{
		"discovery drift": {
			answer: reviewed(reviewedVersion),
			want:   "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE",
			change: func(p *probed, s *tunnel.Selection) {
				s.Expected = &tunnel.Executable{
					Path:   p.target,
					SHA256: strings.Repeat("f", 64),
				}
			},
		},
		"writable": {
			answer: reviewed(reviewedVersion),
			want:   "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
			change: func(p *probed, _ *tunnel.Selection) { must(t, os.Chmod(p.target, 0o777)) },
		},
		"relative": {
			answer: reviewed(reviewedVersion),
			want:   "TUNNEL_CLIENT_SELECTION_INVALID",
			change: func(_ *probed, s *tunnel.Selection) { s.Path = "tunnel-client" },
		},
		"trailing":  {answer: incompatible("0.0.14+build trailing junk\n"), want: "TUNNEL_CLIENT_INCOMPATIBLE", asked: 1},
		"prefix":    {answer: incompatible("prefix 0.0.14+build\n"), want: "TUNNEL_CLIENT_INCOMPATIBLE", asked: 1},
		"two lines": {answer: incompatible("0.0.14+build\nunexpected\n"), want: "TUNNEL_CLIENT_INCOMPATIBLE", asked: 1},
		"other build": {
			answer: incompatible("0.0.14+build (git sha: 1234567)\n"),
			want:   "TUNNEL_CLIENT_INCOMPATIBLE",
			asked:  1,
		},
		"long version": {
			answer: reviewed("1.0.0-" + strings.Repeat("a", 251)),
			want:   "TUNNEL_CLIENT_INCOMPATIBLE",
			asked:  1,
		},
		"both streams": {
			answer: func([]string) (string, string, error) { return "1.0.0", "1.0.0", nil },
			want:   "TUNNEL_CLIENT_INCOMPATIBLE",
			asked:  1,
		},
		"missing flags": {answer: incompatible("1.0.0"), want: "TUNNEL_CLIENT_INCOMPATIBLE", asked: 2},
		"failed": {
			answer: func([]string) (string, string, error) { return "", "", errors.New("exit 1") },
			want:   "TUNNEL_CLIENT_PROBE_FAILED",
			asked:  1,
		},
	} {
		p := newProbed(t, c.answer)
		selection := tunnel.Selection{Path: p.selected}
		if c.change != nil {
			c.change(p, &selection)
		}
		got, err := p.supervisor.Probe(context.Background(), selection)
		if got != nil || err == nil || err.Error() != c.want || len(p.asked) != c.asked {
			t.Error(name, got, err, len(p.asked))
		}
	}
}

// The longest version is one that an answer and the settings still hold.
func TestProbeTakesTheLongestVersion(t *testing.T) {
	longest := "1.0.0-" + strings.Repeat("a", 250)
	p := newProbed(t, reviewed(longest))
	if got, err := p.supervisor.Probe(context.Background(), tunnel.Selection{Path: p.selected}); err != nil || got.Version != longest {
		t.Fatal(got, err)
	}
}

// A link may lead to a name that no message can spell. Another name would be
// saved for it, so it is refused before anything runs.
func TestProbeRefusesANameNoMessageSpells(t *testing.T) {
	p := newProbed(t, reviewed(reviewedVersion))
	unspelled := filepath.Join(filepath.Dir(p.target), "client-\xff")
	if err := os.Rename(p.target, unspelled); err != nil {
		t.Skip("this file system holds no such name:", err)
	}
	must(t, os.Remove(p.selected))
	must(t, os.Symlink(unspelled, p.selected))
	if got, err := p.supervisor.Probe(context.Background(), tunnel.Selection{Path: p.selected}); got != nil || err == nil || err.Error() != "TUNNEL_CLIENT_SELECTION_INVALID" || len(p.asked) != 0 {
		t.Fatal(got, err, p.asked)
	}
}

// The production runner keeps both streams of a real script.
func TestProbeReadsTheStreamsOfARealClient(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	path := filepath.Join(base, "tunnel-client")
	must(t, os.WriteFile(path, []byte("#!/bin/sh\ncase $1 in\n--version) echo 1.0.0 >&2 ;;\n*) echo '"+
		"--profile --profile-dir --tunnel-id --control-plane-api-key-ref --health-listen-addr --mcp-command --json --explain --health.listen-addr --health.url-file --pid.file' ;;\nesac\n"), 0o755))
	s, err := New(Config{
		Root:   filepath.Join(base, "root"),
		Home:   base,
		Temp:   base,
		Anchor: []string{"/anchor"},
	})
	must(t, err)
	got, err := s.Probe(context.Background(), tunnel.Selection{Path: path})
	must(t, err)
	if got.Version != "1.0.0" || got.Executable.Path != path {
		t.Fatalf("probe: %+v", got)
	}
}
