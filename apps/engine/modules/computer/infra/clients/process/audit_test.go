package process

import (
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
)

func TestScalarFilterMasksSyntheticCredentialsAndRetainsDiagnostics(t *testing.T) {
	filter := NewScalarFilter()
	for _, test := range []struct {
		name  string
		input string
		want  string
	}{
		{"github", "prefix ghp_" + strings.Repeat("A", 30) + " suffix", "[REDACTED]"},
		{"service", "prefix sk-" + strings.Repeat("A", 30) + " suffix", "[REDACTED]"},
		{"cloud", "prefix AKIA" + strings.Repeat("A", 16) + " suffix", "[REDACTED]"},
		{"ordinary", "fatal: not a git repository\n", "fatal: not a git repository\n"},
		{"short", "sk-short", "sk-short"},
		{"unicode", "Café 日本語\n", "Café 日本語\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := filter(test.input)
			if err != nil || got != test.want {
				t.Fatalf("unexpected projection: %q, %v", got, err)
			}
		})
	}
}

// The production host shares a single filter across concurrent terminal
// observations. A secret in one stream must not affect another stream.
func TestScalarFilterConcurrentObservations(t *testing.T) {
	filter := NewScalarFilter()
	var workers sync.WaitGroup
	for i := 0; i < 32; i++ {
		workers.Add(1)
		go func(worker int) {
			defer workers.Done()
			for j := 0; j < 100; j++ {
				input, want := "git status: clean", "git status: clean"
				if (worker+j)%2 == 0 {
					input, want = "ghp_"+strings.Repeat("A", 30), "[REDACTED]"
				}
				got, err := filter(input)
				if err != nil || got != want {
					t.Errorf("concurrent filter result = %q, %v; want %q", got, err, want)
					return
				}
			}
		}(i)
	}
	workers.Wait()
}

func TestProductionAuditFilterSyntheticCorpus(t *testing.T) {
	filter := NewScalarFilter()
	for _, test := range []struct {
		name  string
		value string
		state string
		want  string
	}{
		{"pwd", "/tmp/example\n", "filtered", "/tmp/example\n"},
		{"git", " M file.txt\n", "filtered", " M file.txt\n"},
		{"error", "fatal: not a git repository\n", "filtered", "fatal: not a git repository\n"},
		{"utf8", "Café 日本語\n", "filtered", "Café 日本語\n"},
		{"tab", "a\tb\n", "filtered", "a\tb\n"},
		{"binary", string([]byte{0xff}), "withheld", ""},
		{"nul", "a\x00b", "withheld", ""},
		{"overwrite", "a\rb", "withheld", ""},
		{"backspace", "a\bb", "withheld", ""},
		{"bidi", "a\u202eb", "withheld", ""},
		{"ansi", "\x1b[31mred", "withheld", ""},
		{"osc", "\x1b]8;;https://example.test\x07", "withheld", ""},
		{"bearer", "Authorization: Bearer SYNTHETIC", "filtered", "[REDACTED]"},
		{"cookie", "Cookie: session=SYNTHETIC", "filtered", "[REDACTED]"},
		{"password", "password=SYNTHETIC", "filtered", "[REDACTED]"},
		{"flag", "--token SYNTHETIC", "filtered", "[REDACTED]"},
		{"userinfo", "https://fake:SYNTHETIC@example.test", "filtered", "[REDACTED]"},
		{"query", "https://example.test/?token=SYNTHETIC", "filtered", "[REDACTED]"},
		{"pem", "-----BEGIN PRIVATE KEY-----\nSYNTHETIC", "filtered", "[REDACTED]"},
		{"jwt", "eyJabcdefghij.abcdefghij.abcdefghij", "filtered", "[REDACTED]"},
		{"github", "ghp_" + strings.Repeat("A", 30), "filtered", "[REDACTED]"},
		{"service", "sk-" + strings.Repeat("A", 30), "filtered", "[REDACTED]"},
		{"cloud", "AKIA" + strings.Repeat("A", 16), "filtered", "[REDACTED]"},
		{"hex", strings.Repeat("0a1b", 25), "filtered", "[REDACTED]"},
		{"base64", strings.Repeat("aB3d", 25), "filtered", "[REDACTED]"},
		{"oversize", strings.Repeat("x", 65537), "withheld", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := []byte(test.value)
			result := output.Project(output.Capture{
				Stdout:        data,
				OutputDrained: true,
				StdoutNext:    uint64(len(data)),
				StdoutBytes:   uint64(len(data)),
			}, output.ProjectCommand("", filter), filter, connectorclient.AuditCodec{}.Size).Stdout
			if result.State != test.state || result.Text != test.want {
				t.Fatalf("unexpected projection: %#v", result)
			}
		})
	}
}
