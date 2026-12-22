package process

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func identity(value string) (string, error) { return value, nil }
func complete(command, stdout, stderr string) AuditInput {
	return AuditInput{Command: command, Stdout: []byte(stdout), Stderr: []byte(stderr), OutputDrained: true, StdoutNext: uint64(len(stdout)), StdoutBytes: uint64(len(stdout)), StderrNext: uint64(len(stderr)), StderrBytes: uint64(len(stderr))}
}

func TestProjectionSyntheticCorpus(t *testing.T) {
	for _, test := range []struct{ name, value, state, want string }{
		{"pwd", "/tmp/example\n", "filtered", "/tmp/example\n"},
		{"git", " M file.txt\n", "filtered", " M file.txt\n"},
		{"git-error", "fatal: not a git repository\n", "filtered", "fatal: not a git repository\n"},
		{"utf8", "Café 日本語\n", "filtered", "Café 日本語\n"},
		{"tab", "a\tb\n", "filtered", "a\tb\n"},
		{"hash", "b62967ed2d7f44a12c127f952e3fc26f7f23c1ab", "filtered", "b62967ed2d7f44a12c127f952e3fc26f7f23c1ab"},
		{"long-identifier", strings.Repeat("identifier", 12), "filtered", strings.Repeat("identifier", 12)},
		{"invalid-utf8", string([]byte{0xff}), "withheld", ""},
		{"nul", "abc\x00def", "withheld", ""},
		{"carriage-return", "abc\rdef", "withheld", ""},
		{"backspace", "abc\bdef", "withheld", ""},
		{"bidi-control", "abc\u202edef", "withheld", ""},
		{"ansi", "\x1b[31mred", "withheld", ""},
		{"osc", "\x1b]8;;https://example.test\x07", "withheld", ""},
		{"bearer", "Authorization: Bearer FAKE_SECRET", "filtered", "[REDACTED]"},
		{"basic", "Authorization: Basic FAKE_SECRET", "filtered", "[REDACTED]"},
		{"cookie", "Cookie: session=FAKE_SECRET", "filtered", "[REDACTED]"},
		{"set-cookie", "Set-Cookie: session=FAKE_SECRET", "filtered", "[REDACTED]"},
		{"token-flag", "--token FAKE_SECRET", "filtered", "[REDACTED]"},
		{"password", "password=FAKE_SECRET", "filtered", "[REDACTED]"},
		{"userinfo", "https://fake:FAKE_SECRET@example.test", "filtered", "[REDACTED]"},
		{"non-http-userinfo", "ftp://fake:FAKE_SECRET@example.test", "filtered", "[REDACTED]"},
		{"auth-flag", "--auth FAKE_SECRET", "filtered", "[REDACTED]"},
		{"user-flag", "--user fake:FAKE_SECRET", "filtered", "[REDACTED]"},
		{"short-user-flag", "curl " + "-u fake:FAKE_SECRET example.test", "filtered", "[REDACTED]"},
		{"query", "https://example.test/?token=FAKE_SECRET", "filtered", "[REDACTED]"},
		{"pem", "-----BEGIN PRIVATE KEY-----\nFAKE_SECRET", "filtered", "[REDACTED]"},
		{"jwt", "eyJabcdefghij.abcdefghij.abcdefghij", "filtered", "[REDACTED]"},
		{"encoded-context", "base64 --decode FAKE_SECRET", "filtered", "[REDACTED]"},
		{"opaque-hex", strings.Repeat("0a1b", 25), "filtered", "[REDACTED]"},
		{"opaque-base64", strings.Repeat("aB3d", 25), "filtered", "[REDACTED]"},
		{"too-large", strings.Repeat("x", sourceLimit+1), "withheld", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := ProjectAudit(complete("git status", test.value, ""), identity).Stdout
			if got.State != test.state || got.Text != test.want || strings.Contains(got.Text, "FAKE_SECRET") {
				t.Fatalf("unexpected filtered projection: %#v", got)
			}
		})
	}
}

func TestProjectionNeverExposesIncompleteOrInlineInputs(t *testing.T) {
	in := complete("cat <<EOF\nFAKE_SECRET\nEOF", "partial", "error")
	in.OutputLimited = true
	got := ProjectAudit(in, identity)
	if got.Command.State != "withheld" || got.Command.Text != "" || got.Stdout.State != "unavailable" || got.Stdout.Text != "" || got.Stderr.Text != "" {
		t.Fatal("incomplete input escaped")
	}
	in = complete("pwd", "text", "")
	in.StdoutNext--
	if out := ProjectAudit(in, identity).Stdout; out.State != "unavailable" || out.Text != "" {
		t.Fatal("invalid offsets escaped")
	}
}

func TestProjectionFiltersBeforeValidUTF8Truncation(t *testing.T) {
	in := complete("git status", strings.Repeat("a", excerptLimit-1)+"é"+"\npassword=FAKE_SECRET", "")
	got := ProjectAudit(in, identity).Stdout
	if got.Text != "[REDACTED]" || strings.Contains(got.Text, "FAKE_SECRET") {
		t.Fatal("secret beyond excerpt boundary escaped filtering")
	}
	in = complete("git status", strings.Repeat("a", excerptLimit-1)+"é", "")
	got = ProjectAudit(in, identity).Stdout
	if got.State != "filtered-truncated" || !utf8.ValidString(got.Text) || len(got.Text) > excerptLimit {
		t.Fatal("invalid truncated text")
	}
}

func TestProjectionFilterFailureNeverReturnsInput(t *testing.T) {
	in := complete("git status", "example", "")
	for _, filter := range []AuditScalarFilter{nil, func(string) (string, error) { return "private error", errors.New("private error") }, func(string) (string, error) { panic("private panic") }} {
		got := ProjectAudit(in, filter)
		encoded, err := json.Marshal(got)
		if err != nil || got.Stdout.State != "unavailable" || strings.Contains(string(encoded), "example") || strings.Contains(string(encoded), "private") {
			t.Fatal("failure exposed data")
		}
	}
}

func TestProjectionBoundsEncodedEntry(t *testing.T) {
	in := complete(strings.Repeat("\"", excerptLimit), strings.Repeat("\"", excerptLimit), strings.Repeat("\"", excerptLimit))
	got := ProjectAudit(in, identity)
	encoded, err := json.Marshal(got)
	if err != nil || len(encoded) > entryLimit {
		t.Fatal("encoded entry exceeded limit")
	}
}

func TestProjectionBoundsEncodedEntryWhenOutputIsIncomplete(t *testing.T) {
	in := complete(strings.Repeat("&", excerptLimit), "partial", "")
	in.OutputLimited = true
	got := ProjectAudit(in, identity)
	encoded, err := json.Marshal(got)
	if err != nil || len(encoded) > entryLimit || got.Command.State != "withheld" || got.Command.Reason != "entry_limit" || got.Stdout.Reason != "source_incomplete" || got.Stderr.Reason != "source_incomplete" {
		t.Fatal("incomplete capture exceeded encoded entry limit")
	}
}

func TestCommandIsFilteredBeforeRetainedAndRawInputIsIgnored(t *testing.T) {
	command := ProjectAuditCommand("git --password=FAKE_SECRET", identity)
	in := complete("raw FAKE_SECRET", "ordinary output", "")
	got := ProjectAuditWithCommand(in, command, identity)
	encoded, err := json.Marshal(got)
	if err != nil || strings.Contains(string(encoded), "FAKE_SECRET") || got.Command.Text != "[REDACTED]" || got.Stdout.Text != "ordinary output" {
		t.Fatal("command was not filtered before retention")
	}
	got = ProjectAuditWithCommand(in, AuditCommand{}, identity)
	if got.Command.State != "unavailable" || got.Command.Text != "" {
		t.Fatal("zero command exposed unfiltered input")
	}
}

func TestCommandMasksAdditionalCredentialForms(t *testing.T) {
	for _, command := range []string{"curl " + "-u fake:FAKE_SECRET example.test", "curl " + "-ufake:FAKE_SECRET example.test", "tool --auth FAKE_SECRET", "git fetch ssh://fake:FAKE_SECRET@example.test/repo"} {
		got := ProjectAuditCommand(command, identity).excerpt
		if got.State != "filtered" || got.Text != "[REDACTED]" {
			t.Fatalf("credential-bearing command escaped masking: %#v", got)
		}
	}
}

func TestInlineCommandBodiesAreNotRetained(t *testing.T) {
	for _, command := range []string{
		"printf first\n\nprintf second",
		"python3 -c 'print(42)'",
		"python3 -B -c 'print(42)'",
		"python3 -Bc 'print(42)'",
		"python3 -W ignore -c 'print(42)'",
		"/usr/bin/node -e 'console.log(42)'",
		"pwd && bash -c 'echo 42'",
		"cat <<EOF\nprivate fixture\nEOF",
	} {
		result := ProjectAuditCommand(command, identity).excerpt
		if result.State != "withheld" || result.Reason != "inline_body" || result.Text != "" {
			t.Fatalf("inline command retained: %#v", result)
		}
	}
	for _, command := range []string{"pwd", "git status --short", "git config user.name"} {
		result := ProjectAuditCommand(command, identity).excerpt
		if result.State != "filtered" || result.Text != command {
			t.Fatalf("ordinary command not retained: %#v", result)
		}
	}
}

// The audit detail as sent and as measured against the entry limit.
func TestAuditDetailsGoldenBytes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value AuditDetails
		want  string
	}{
		{"AuditFull", AuditDetails{Command: AuditExcerpt{State: "filtered", Text: "a<b>&c\u2028ж"}, Stdout: AuditExcerpt{State: "withheld", Reason: "entry_limit"}, Stderr: AuditExcerpt{State: "filtered-truncated", Reason: "reason", Text: "text"}}, `{"command":{"state":"filtered","text":"a\u003cb\u003e\u0026c\u2028ж"},"stdout":{"state":"withheld","reason":"entry_limit"},"stderr":{"state":"filtered-truncated","reason":"reason","text":"text"}}`},
		{"AuditZero", AuditDetails{}, `{"command":{"state":""},"stdout":{"state":""},"stderr":{"state":""}}`},
	} {
		got, err := json.Marshal(tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		var read AuditDetails
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}

// The entry bound is inclusive: exactly entryLimit encoded bytes are kept and
// one more withholds the output streams.
func TestProjectionEntryBoundIsExact(t *testing.T) {
	command, stdout, stderr := strings.Repeat(">", 900), strings.Repeat("<", 900), strings.Repeat("&", 227)+"aaaa"
	got := ProjectAudit(complete(command, stdout, stderr), identity)
	encoded, err := json.Marshal(got)
	if err != nil || len(encoded) != entryLimit || got.Command.Text != command || got.Stdout.Text != stdout || got.Stderr.Text != stderr {
		t.Fatal("an entry of exactly the limit was not kept", len(encoded), err)
	}
	got = ProjectAudit(complete(command, stdout, stderr+"a"), identity)
	withheld := AuditExcerpt{State: "withheld", Reason: "entry_limit"}
	if got.Command.Text != command || got.Stdout != withheld || got.Stderr != withheld {
		t.Fatalf("one byte over the limit: %+v", got)
	}
}
