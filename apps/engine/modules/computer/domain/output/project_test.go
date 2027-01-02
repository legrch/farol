package output

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func unchanged(value string) (string, error) { return value, nil }

// measured stands for the adapter's codec where only an ordinary size matters.
type measured struct{}

func (measured) measure(details process.AuditDetails) (int, error) {
	encoded, err := json.Marshal(details)
	return len(encoded), err
}

// sizes answers one size per measurement and repeats the last.
type sizes []int

func (s *sizes) measure(process.AuditDetails) (int, error) {
	next := (*s)[0]
	if len(*s) > 1 {
		*s = (*s)[1:]
	}
	return next, nil
}

// unmeasured refuses to answer; its size alone would fit.
type unmeasured struct{}

func (unmeasured) measure(process.AuditDetails) (int, error) {
	return 0, errors.New("unmeasured")
}

// captured is a command and the complete streams of its end.
type captured struct {
	Capture
	command string
}

// projectAudit filters the command and then projects it with the streams, as a
// start and then an end do.
func projectAudit(in captured, filter Filter, codec Size) process.AuditDetails {
	return Project(in.Capture, ProjectCommand(in.command, filter), filter, codec)
}

func complete(command, stdout, stderr string) captured {
	return captured{
		command: command,
		Capture: Capture{
			Stdout:        []byte(stdout),
			Stderr:        []byte(stderr),
			OutputDrained: true,
			StdoutNext:    uint64(len(stdout)),
			StdoutBytes:   uint64(len(stdout)),
			StderrNext:    uint64(len(stderr)),
			StderrBytes:   uint64(len(stderr)),
		},
	}
}

func TestProjectionSyntheticCorpus(t *testing.T) {
	for _, test := range []struct {
		name  string
		value string
		state string
		want  string
	}{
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
		{"too-large", strings.Repeat("x", 64*1024+1), "withheld", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := projectAudit(complete("git status", test.value, ""), unchanged, measured{}.measure).Stdout
			if got.State != test.state || got.Text != test.want || strings.Contains(got.Text, "FAKE_SECRET") {
				t.Fatalf("unexpected filtered projection: %#v", got)
			}
		})
	}
}

func TestProjectionNeverExposesIncompleteOrInlineInputs(t *testing.T) {
	in := complete("cat <<EOF\nFAKE_SECRET\nEOF", "partial", "error")
	in.OutputLimited = true
	got := projectAudit(in, unchanged, measured{}.measure)
	if got.Command.State != "withheld" || got.Command.Text != "" || got.Stdout.State != "unavailable" || got.Stdout.Text != "" || got.Stderr.Text != "" {
		t.Fatal("incomplete input escaped")
	}
	in = complete("pwd", "text", "")
	in.StdoutNext--
	if out := projectAudit(in, unchanged, measured{}.measure).Stdout; out.State != "unavailable" || out.Text != "" {
		t.Fatal("invalid offsets escaped")
	}
}

func TestProjectionFiltersBeforeValidUTF8Truncation(t *testing.T) {
	in := complete("git status", strings.Repeat("a", 2*1024-1)+"é"+"\npassword=FAKE_SECRET", "")
	got := projectAudit(in, unchanged, measured{}.measure).Stdout
	if got.Text != "[REDACTED]" || strings.Contains(got.Text, "FAKE_SECRET") {
		t.Fatal("secret beyond excerpt boundary escaped filtering")
	}
	in = complete("git status", strings.Repeat("a", 2*1024-1)+"é", "")
	got = projectAudit(in, unchanged, measured{}.measure).Stdout
	if got.State != "filtered-truncated" || !utf8.ValidString(got.Text) || len(got.Text) > 2*1024 {
		t.Fatal("invalid truncated text")
	}
}

func TestProjectionFilterFailureNeverReturnsInput(t *testing.T) {
	in := complete("git status", "example", "")
	for _, filter := range []Filter{nil, func(string) (string, error) { return "private error", errors.New("private error") }, func(string) (string, error) { panic("private panic") }} {
		got := projectAudit(in, filter, measured{}.measure)
		encoded, err := json.Marshal(got)
		if err != nil || got.Stdout.State != "unavailable" || strings.Contains(string(encoded), "example") || strings.Contains(string(encoded), "private") {
			t.Fatal("failure exposed data")
		}
	}
}

// The bound is the codec's length: an entry over the limit loses the streams
// first and the command only when it is still over, and an entry nobody can
// measure keeps no text.
func TestProjectionBoundsTheMeasuredEntry(t *testing.T) {
	const entryLimit = 12 * 1024
	in := complete("pwd", "out", "err")
	withheld := process.AuditExcerpt{
		State:  "withheld",
		Reason: "entry_limit",
	}
	command := process.AuditExcerpt{
		State: "filtered",
		Text:  "pwd",
	}
	stdout, stderr := process.AuditExcerpt{
		State: "filtered",
		Text:  "out",
	}, process.AuditExcerpt{
		State: "filtered",
		Text:  "err",
	}
	for name, test := range map[string]struct {
		codec Size
		want  process.AuditDetails
	}{
		"at the limit": {(&sizes{entryLimit}).measure, process.AuditDetails{
			Command: command,
			Stdout:  stdout,
			Stderr:  stderr,
		}},
		"over once": {(&sizes{entryLimit + 1, entryLimit}).measure, process.AuditDetails{
			Command: command,
			Stdout:  withheld,
			Stderr:  withheld,
		}},
		"still over": {(&sizes{entryLimit + 1}).measure, process.AuditDetails{
			Command: withheld,
			Stdout:  withheld,
			Stderr:  withheld,
		}},
		"unmeasurable": {unmeasured{}.measure, process.AuditDetails{
			Command: withheld,
			Stdout:  withheld,
			Stderr:  withheld,
		}},
		"without a codec": {nil, process.AuditDetails{
			Command: withheld,
			Stdout:  withheld,
			Stderr:  withheld,
		}},
	} {
		if got := projectAudit(in, unchanged, test.codec); got != test.want {
			t.Fatalf("%s: %+v", name, got)
		}
	}
}

func TestCommandIsFilteredBeforeRetainedAndRawInputIsIgnored(t *testing.T) {
	command := ProjectCommand("git --password=FAKE_SECRET", unchanged)
	in := complete("raw FAKE_SECRET", "ordinary output", "")
	got := Project(in.Capture, command, unchanged, measured{}.measure)
	encoded, err := json.Marshal(got)
	if err != nil || strings.Contains(string(encoded), "FAKE_SECRET") || got.Command.Text != "[REDACTED]" || got.Stdout.Text != "ordinary output" {
		t.Fatal("command was not filtered before retention")
	}
	got = Project(in.Capture, CommandExcerpt{}, unchanged, measured{}.measure)
	if got.Command.State != "unavailable" || got.Command.Text != "" {
		t.Fatal("zero command exposed unfiltered input")
	}
}

func TestCommandMasksAdditionalCredentialForms(t *testing.T) {
	for _, command := range []string{"curl " + "-u fake:FAKE_SECRET example.test", "curl " + "-ufake:FAKE_SECRET example.test", "tool --auth FAKE_SECRET", "git fetch ssh://fake:FAKE_SECRET@example.test/repo"} {
		got := ProjectCommand(command, unchanged).excerpt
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
		result := ProjectCommand(command, unchanged).excerpt
		if result.State != "withheld" || result.Reason != "inline_body" || result.Text != "" {
			t.Fatalf("inline command retained: %#v", result)
		}
	}
	for _, command := range []string{"pwd", "git status --short", "git config user.name"} {
		result := ProjectCommand(command, unchanged).excerpt
		if result.State != "filtered" || result.Text != command {
			t.Fatalf("ordinary command not retained: %#v", result)
		}
	}
}

func TestCommandLine(t *testing.T) {
	for input, want := range map[string]string{
		"  a\t   b\u2003c  ":     "a b c",
		strings.Repeat("界", 400): strings.Repeat("界", 400),
		strings.Repeat("界", 401): strings.Repeat("界", 399) + "…",
	} {
		if got := ProjectCommand(input, func(s string) (string, error) { return s, nil }).Line(); got != want {
			t.Fatal(got)
		}
	}
	if ProjectCommand("private", nil).Line() != "" {
		t.Fatal("unavailable command shown")
	}
}
