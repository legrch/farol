package output

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestPreparation(t *testing.T) {
	for _, test := range []struct {
		source Source
		reason string
		masked string
	}{
		{Command("pwd"), "", "pwd"},
		{Command("python3 -c 'print(42)'"), "inline_body", ""},
		{Command("pwd\nwhoami"), "inline_body", ""},
		{Stream([]byte("pwd\nwhoami")), "", "pwd\nwhoami"},
		{Stream([]byte("password=example")), "", "[REDACTED]"},
		{Command(strings.Repeat("aB3d", 24)), "", "[REDACTED]"},
		{Stream([]byte{0xff}), "invalid_utf8", ""},
		{Stream([]byte("abc\u2029")), "ambiguous_control", ""},
		{Command(strings.Repeat("x", sourceLimit) + "\xff"), "invalid_utf8", ""},
		{Stream([]byte(strings.Repeat("x", sourceLimit) + "\xff")), "source_too_large", ""},
	} {
		if test.source.Rejection().Reason != test.reason || test.source.Masked() != test.masked {
			t.Fatalf("unexpected preparation for %q", test.reason)
		}
	}
}

func TestFilteredChecksWholeResult(t *testing.T) {
	prefix := strings.Repeat("a", excerptLimit-1)
	for _, suffix := range []string{"\xff", "\x00", "\u2028", "password", strings.Repeat("x", sourceLimit)} {
		if got := Filtered(prefix + "é" + suffix); got != empty("unavailable", "filter_failed") {
			t.Fatal("unsafe filter result retained")
		}
	}
	if got := Filtered(prefix + "é"); got.State != "filtered-truncated" || got.Text != prefix {
		t.Fatal("excerpt split a rune")
	}
	if got := Filtered(prefix + "b"); got.State != "filtered" || got.Text != prefix+"b" {
		t.Fatal("exact excerpt limit was shortened")
	}
	if got := Filtered(strings.Repeat("a", sourceLimit)); got.State != "filtered-truncated" || len(got.Text) != excerptLimit {
		t.Fatal("exact source limit was rejected")
	}
}

func TestCompleteCapture(t *testing.T) {
	in := Capture{
		OutputDrained: true,
		Stdout:        []byte("ab"),
		StdoutNext:    2,
		StdoutBytes:   2,
	}
	if !in.Complete() {
		t.Fatal("complete capture rejected")
	}
	for _, change := range []func(*Capture){
		func(c *Capture) { c.OutputDrained = false },
		func(c *Capture) { c.OutputLimited = true },
		func(c *Capture) { c.StdoutOffset++ },
		func(c *Capture) { c.StderrOffset++ },
		func(c *Capture) { c.StdoutNext++; c.StdoutBytes++ },
		func(c *Capture) { c.StderrNext++; c.StderrBytes++ },
		func(c *Capture) { c.StdoutBytes++ },
		func(c *Capture) { c.StderrBytes++ },
	} {
		incomplete := in
		change(&incomplete)
		if incomplete.Complete() {
			t.Fatal("incomplete capture accepted")
		}
	}
}

func TestEntryLimit(t *testing.T) {
	if !Fits(12*1024) || Fits(12*1024+1) {
		t.Fatal("incorrect measured size limit")
	}
	details := process.AuditDetails{
		Command: Filtered("pwd"),
		Stdout:  Filtered(strings.Repeat("y", excerptLimit+1)),
		Stderr:  empty("withheld", "invalid_utf8"),
	}
	withheld := empty("withheld", "entry_limit")
	reduced := WithoutStreams(details)
	if reduced.Command != details.Command || reduced.Stdout != withheld || reduced.Stderr != details.Stderr {
		t.Fatal("only projected streams should be withheld")
	}
	if got := WithoutCommand(reduced); got.Command != withheld || got.Stdout != withheld || got.Stderr != details.Stderr {
		t.Fatal("unexpected fallback after second measurement")
	}
}
