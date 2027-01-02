package filesystem

import (
	"bytes"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestMutationEditBOMMixedEndingsAndSimultaneousMatches(t *testing.T) {
	input := append([]byte{0xef, 0xbb, 0xbf}, []byte("first\r\nsecond\nfinal")...)
	output, err := editPayload(input, []mutation.TextEdit{{
		OldText: "first\n",
		NewText: "first2\ninsert\n",
	}, {
		OldText: "second\n",
		NewText: "second2\n",
	}, {
		OldText: "final",
		NewText: "tail\nlast",
	}})
	want := append([]byte{0xef, 0xbb, 0xbf}, []byte("first2\r\ninsert\r\nsecond2\ntail\nlast")...)
	if err != nil || !bytes.Equal(output, want) {
		t.Fatalf("%q %v", output, err)
	}
	output, err = editPayload([]byte("alpha beta"), []mutation.TextEdit{{
		OldText: "alpha",
		NewText: "beta",
	}, {
		OldText: "beta",
		NewText: "gamma",
	}})
	if err != nil || string(output) != "beta gamma" {
		t.Fatalf("replacements cascaded %q %v", output, err)
	}
}
func TestMutationEditUniqueOverlapAndInvalidNormalizedEdits(t *testing.T) {
	cases := []struct {
		source string
		edits  []mutation.TextEdit
		code   string
	}{
		{"aaa", []mutation.TextEdit{{OldText: "aa", NewText: "b"}}, "WORKSPACE_EDIT_NOT_UNIQUE"},
		{"alpha beta", []mutation.TextEdit{{
			OldText: "alpha",
			NewText: "x",
		}, {
			OldText: "ha beta",
			NewText: "y",
		}}, "WORKSPACE_EDIT_OVERLAP"},
		{"alpha", []mutation.TextEdit{{OldText: "missing", NewText: "x"}}, "WORKSPACE_EDIT_NO_MATCH"},
		{"alpha\r\n", []mutation.TextEdit{{OldText: "alpha\r\n", NewText: "alpha\n"}}, "WORKSPACE_INVALID_REQUEST"},
		{string([]byte{255}), []mutation.TextEdit{{OldText: "alpha", NewText: "x"}}, "WORKSPACE_NOT_TEXT"},
		{"alpha\x00tail", []mutation.TextEdit{{OldText: "alpha", NewText: "beta"}}, "WORKSPACE_NOT_TEXT"},
		{"a\x00b\x00", []mutation.TextEdit{{OldText: "a", NewText: "cc"}}, "WORKSPACE_NOT_TEXT"},         // UTF-16LE
		{"\x00a\x00b", []mutation.TextEdit{{OldText: "a", NewText: "cc"}}, "WORKSPACE_NOT_TEXT"},         // UTF-16BE
		{"\xff\xfea\x00b\x00", []mutation.TextEdit{{OldText: "a", NewText: "cc"}}, "WORKSPACE_NOT_TEXT"}, // with a mark
		{"\xfe\xff\x00a\x00b", []mutation.TextEdit{{OldText: "a", NewText: "cc"}}, "WORKSPACE_NOT_TEXT"}, // with a mark
	}
	for _, c := range cases {
		_, err := editPayload([]byte(c.source), c.edits)
		nativeCode(t, err, c.code)
	}
}

// Every line ending the edit does not touch stays, and inserted lines take the
// ending of the line they start on, or of the one before a last line without.
func TestMutationEditLineEndings(t *testing.T) {
	for _, c := range []struct {
		name   string
		before string
		after  string
		edits  []mutation.TextEdit
	}{
		{"mixed", "first\r\nkeep\nchange this\nlast\n", "first\r\nkeep\nchange that\nlast\n", []mutation.TextEdit{{
			OldText: "this",
			NewText: "that",
		}}},
		{"inserted into mixed", "one\r\ntwo\nthree\r\nfour\n", "1\r\ntwo\ntwo-b\n3\r\n3-b\r\nfour\n",
			[]mutation.TextEdit{{
				OldText: "three",
				NewText: "3\n3-b",
			}, {
				OldText: "one",
				NewText: "1",
			}, {
				OldText: "two",
				NewText: "two\ntwo-b",
			}}},
		{"only LF", "alpha\nbeta\ngamma\n", "alpha\nbeta-1\nbeta-2\ngamma\n", []mutation.TextEdit{{
			OldText: "beta",
			NewText: "beta-1\r\nbeta-2",
		}}},
		{"only CRLF", "alpha\r\nbeta\r\ngamma\r\n", "alpha\r\nBETA\r\nGAMMA\r\nDELTA\r\n", []mutation.TextEdit{{
			OldText: "beta\ngamma",
			NewText: "BETA\nGAMMA\nDELTA",
		}}},
		{"mark and mixed", "\ufeffhead\r\nbody\ntail", "\ufeffhead\r\nBODY\ntail", []mutation.TextEdit{{
			OldText: "body",
			NewText: "BODY",
		}}},
		{"last line without one", "alpha\nbeta\r\ngamma", "alpha\nbeta\r\ngamma\r\ndelta", []mutation.TextEdit{{
			OldText: "gamma",
			NewText: "gamma\ndelta",
		}}},
		{"none at all", "single line", "single\nline", []mutation.TextEdit{{
			OldText: "single line",
			NewText: "single\nline",
		}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got, err := editPayload([]byte(c.before), c.edits); err != nil || string(got) != c.after {
				t.Fatalf("%q %v", got, err)
			}
		})
	}
}
