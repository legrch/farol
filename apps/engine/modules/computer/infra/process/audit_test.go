package process

import (
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
)

func TestScalarFilterMasksSyntheticCredentialsAndRetainsDiagnostics(t *testing.T) {
	filter := NewScalarFilter()
	for _, test := range []struct {
		name, input, want string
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
	for _, test := range []struct{ name, value, state, want string }{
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
			result := processsvc.ProjectAudit(processsvc.AuditInput{Stdout: data, OutputDrained: true, StdoutNext: uint64(len(data)), StdoutBytes: uint64(len(data))}, filter, AuditCodec{}).Stdout
			if result.State != test.state || result.Text != test.want {
				t.Fatalf("unexpected projection: %#v", result)
			}
		})
	}
}

// The audit detail as sent and as measured against the entry limit.
func TestAuditDetailsGoldenBytes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value processsvc.AuditDetails
		want  string
	}{
		{"AuditFull", processsvc.AuditDetails{Command: processsvc.AuditExcerpt{State: "filtered", Text: "a<b>&c\u2028ж"}, Stdout: processsvc.AuditExcerpt{State: "withheld", Reason: "entry_limit"}, Stderr: processsvc.AuditExcerpt{State: "filtered-truncated", Reason: "reason", Text: "text"}}, `{"command":{"state":"filtered","text":"a\u003cb\u003e\u0026c\u2028ж"},"stdout":{"state":"withheld","reason":"entry_limit"},"stderr":{"state":"filtered-truncated","reason":"reason","text":"text"}}`},
		{"AuditZero", processsvc.AuditDetails{}, `{"command":{"state":""},"stdout":{"state":""},"stderr":{"state":""}}`},
	} {
		got, err := json.Marshal(auditRecord(tc.value))
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		if size, err := (AuditCodec{}).Size(tc.value); err != nil || size != len(tc.want) {
			t.Error(tc.name, "measured another form", size, err)
		}
		var read auditDetails
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(read, auditRecord(tc.value)) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}

func keepAudit(value string) (string, error) { return value, nil }

func completeAudit(command, stdout, stderr string) processsvc.AuditInput {
	return processsvc.AuditInput{Command: command, Stdout: []byte(stdout), Stderr: []byte(stderr), OutputDrained: true, StdoutNext: uint64(len(stdout)), StdoutBytes: uint64(len(stdout)), StderrNext: uint64(len(stderr)), StderrBytes: uint64(len(stderr))}
}

// The application's excerpt and entry limits.
const auditExcerptLimit, auditEntryLimit = 2 * 1024, 12 * 1024

func TestProjectionBoundsEncodedEntry(t *testing.T) {
	quotes := strings.Repeat("\"", auditExcerptLimit)
	got := processsvc.ProjectAudit(completeAudit(quotes, quotes, quotes), keepAudit, AuditCodec{})
	encoded, err := json.Marshal(auditRecord(got))
	if err != nil || len(encoded) > auditEntryLimit {
		t.Fatal("encoded entry exceeded limit")
	}
}

func TestProjectionBoundsEncodedEntryWhenOutputIsIncomplete(t *testing.T) {
	in := completeAudit(strings.Repeat("&", auditExcerptLimit), "partial", "")
	in.OutputLimited = true
	got := processsvc.ProjectAudit(in, keepAudit, AuditCodec{})
	encoded, err := json.Marshal(auditRecord(got))
	if err != nil || len(encoded) > auditEntryLimit || got.Command.State != "withheld" || got.Command.Reason != "entry_limit" || got.Stdout.Reason != "source_incomplete" || got.Stderr.Reason != "source_incomplete" {
		t.Fatal("incomplete capture exceeded encoded entry limit")
	}
}

// The entry bound is inclusive: exactly the limit in encoded bytes is kept and
// one more withholds the output streams.
func TestProjectionEntryBoundIsExact(t *testing.T) {
	command, stdout, stderr := strings.Repeat(">", 900), strings.Repeat("<", 900), strings.Repeat("&", 227)+"aaaa"
	got := processsvc.ProjectAudit(completeAudit(command, stdout, stderr), keepAudit, AuditCodec{})
	encoded, err := json.Marshal(auditRecord(got))
	if err != nil || len(encoded) != auditEntryLimit || got.Command.Text != command || got.Stdout.Text != stdout || got.Stderr.Text != stderr {
		t.Fatal("an entry of exactly the limit was not kept", len(encoded), err)
	}
	got = processsvc.ProjectAudit(completeAudit(command, stdout, stderr+"a"), keepAudit, AuditCodec{})
	withheld := client.AuditExcerpt{State: "withheld", Reason: "entry_limit"}
	if got.Command.Text != command || got.Stdout != withheld || got.Stderr != withheld {
		t.Fatalf("one byte over the limit: %+v", got)
	}
}
