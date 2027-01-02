package outcome

import (
	"encoding/base64"
	"math"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestCut(t *testing.T) {
	for name, test := range map[string]struct {
		part    string
		offset  uint64
		more    bool
		length  int
		skipped int
		text    string
		plain   bool
	}{
		"plain":                 {"abc", 0, true, 3, 0, "abc", true},
		"empty":                 {"", 5, true, 0, 0, "", true},
		"cut character, more":   {"a\xe2\x82", 0, true, 1, 0, "a", true},
		"cut character, ended":  {"a\xe2\x82", 0, false, 3, 0, "a\uFFFD", true},
		"rest of a character":   {"\x82\xacb", 9, true, 3, 2, "b", true},
		"rest at the beginning": {"\x82\xacb", 0, true, 3, 0, "", false},
		"NUL":                   {"a\x00", 0, true, 2, 0, "", false},
		"four bytes":            {"\xf0\x9f\x98", 0, true, 0, 0, "", true},
	} {
		got := cut([]byte(test.part), test.offset, test.more)
		if got.length != test.length || got.skipped != test.skipped || got.plain != test.plain || got.plain && got.text != test.text {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// Read on from each Next, a stream comes out whole whatever it holds.
func FuzzCut(f *testing.F) {
	f.Add([]byte("a€😀b"), 3)
	f.Add([]byte("\xff\x80\x80\x80\x80\xf0"), 1)
	f.Fuzz(func(t *testing.T, all []byte, size int) {
		if size < 4 || size > 64 || len(all) > 4096 {
			return
		}
		var text strings.Builder
		plain := true
		for at := 0; at < len(all); {
			end := min(at+size, len(all))
			w := cut(all[at:end], uint64(at), end < len(all))
			if w.length <= 0 || w.length > end-at {
				t.Fatalf("%q at %d: %+v", all, at, w)
			}
			plain = plain && w.plain
			text.WriteString(w.text)
			at += w.length
		}
		if utf8.Valid(all) && !strings.Contains(string(all), "\x00") && (!plain || text.String() != string(all)) {
			t.Errorf("%q became %q", all, text.String())
		}
	})
}

func TestCommand(t *testing.T) {
	look := func(state, root, stdout string, total int) *document.Object {
		pair := func(key string, value any) document.Pair {
			return document.Pair{
				Key:   key,
				Value: value,
			}
		}
		return document.New(pair("state", state), pair("rootState", root),
			pair("stdoutBase64", base64.StdEncoding.EncodeToString([]byte(stdout))), pair("stdoutOffset", "0"),
			pair("stdoutNext", strconv.Itoa(len(stdout))), pair("stdoutBytes", strconv.Itoa(total)),
			pair("stderrBase64", ""), pair("stderrOffset", "0"), pair("stderrNext", "0"), pair("stderrBytes", "0"))
	}
	data, notes := command(look("running", "running", "a\xe2", 2))
	if data.Text("stdout") != "a" || data.Text("stdoutNext") != "1" || len(notes) != 1 || !strings.HasPrefix(notes[0], "Partial: the command is still running.") {
		t.Errorf("%s %q", document.Compact(data), notes)
	}
	if _, held := data.Member("stdoutBase64"); held {
		t.Error("text and bytes both")
	}
	data, notes = command(look("terminal", "exited", "a\x00", 9))
	if data.Text("stdoutBase64") != "YQA=" || len(notes) != 2 || !strings.HasPrefix(notes[0], "Partial: 7 more bytes of stdout are not here") {
		t.Errorf("%s %q", document.Compact(data), notes)
	}
	for text, want := range map[string]bool{
		"fatal: not a git repository: /x\n":                           true,
		"ok\nfatal: gitfile does not point to a valid repository: /x": true,
		"fatal: not a git repository: '/x'":                           false,
		"a fatal: not a git repository: /x":                           false,
	} {
		if _, notes = command(look("terminal", "exited", text, len(text))); (len(notes) == 1) != want {
			t.Errorf("%q: %q", text, notes)
		}
	}
	for root, want := range map[string]string{
		"running": "Farol cannot tell",
		"exited":  "The command ended with",
	} {
		if _, notes = command(look("unknown", root, "", 0)); len(notes) != 1 || !strings.HasPrefix(notes[0], want) {
			t.Errorf("%s: %q", root, notes)
		}
	}
}

func TestDecimal(t *testing.T) {
	for text, want := range map[string]uint64{
		"0":                    0,
		"9007199254740993":     9007199254740993,
		"18446744073709551616": math.MaxUint64,
		"x":                    0,
	} {
		if Decimal(text) != want {
			t.Error(text, Decimal(text))
		}
	}
}

func TestOrdinaryExitPreservesBothCleanupFacts(t *testing.T) {
	source := document.New().With("state", "exited").With("groupCleanup", "confirmed").With("descendantCleanup", "unverified").With("stdoutDropped", "125")
	data, notes := command(source)
	if data.Text("descendantCleanup") != "unverified" || len(notes) != 1 || !strings.Contains(notes[0], "125 bytes of stdout") {
		t.Fatal(data, notes)
	}
	for _, full := range []bool{false, true} {
		answer := Explain("computer_shell_read", catalogue.Read, document.New().With("status", "ok").With("data", source.With("full", full)), false, false)
		result := WithoutEcho(answer).At("data")
		if result.Text("groupCleanup") != "confirmed" || result.Text("descendantCleanup") != "unverified" {
			t.Fatal(full, result)
		}
	}
	for _, changed := range []*document.Object{source.With("state", "unknown"), source.With("cancelRequested", true), source.With("groupCleanup", "unverified")} {
		if data, _ := command(changed); data.Text("descendantCleanup") != "unverified" {
			t.Fatal("lost relevant cleanup evidence")
		}
	}
}
