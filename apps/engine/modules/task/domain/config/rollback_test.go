package config

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func managed(m markers, body string) string { return m.begin + "\n" + body + "\n" + m.end }

func insert(text string, i int, part string) string {
	if i > 0 {
		part = "\n" + part
	}
	return text[:i] + part + "\n" + text[i:]
}

func TestOwnerBytes(t *testing.T) {
	for _, owner := range []string{"", "a = 1", "a = 1\n", "a = 1\nb = 2\n", "a = 1\nb = 2", "a = 1\n\nb = 2\n", "a = 1\r\nb = 2\r\n", "a = 1\r\nb = 2", "\n", "\nb = 2\n", "\xff\x00—\r\n"} {
		for i := 0; i <= len(owner); i++ {
			if i != 0 && i != len(owner) && owner[i-1] != '\n' && !(owner[i] == '\n' && owner[i-1] != '\r') {
				continue
			}
			for _, m := range []markers{block, selection} {
				got, err := Rollback(insert(owner, i, managed(m, "x = 1")))
				if err != nil || got.Text != owner || got.Block != (m == block) || got.Selection != (m == selection) {
					t.Errorf("%q at %d: %+v %v", owner, i, got, err)
				}
			}
		}
	}
}

func TestMarkers(t *testing.T) {
	for _, m := range []markers{block, selection} {
		region := managed(m, "x = 1")
		for _, broken := range []string{m.end, m.begin, region + "\n" + region, "x " + region, m.begin + " tail\n" + m.end, region + " tail", m.end + "\n" + region, m.begin + "\nx " + m.end, region + "\n" + m.end} {
			if _, err := Rollback(broken); err != domain.ErrConfigMalformed {
				t.Errorf("accepted %q", broken)
			}
		}
		for _, layout := range []string{"a = 1\n@\nb = 2\n", "a = 1\n\n@\nb = 2\n", "a = 1\n@\n\nb = 2\n", "a = 1\r\n@\r\nb = 2\r\n", "a = 1\r\n\r\n@\r\nb = 2\r\n"} {
			after, err := Rollback(strings.Replace(layout, "@", region, 1))
			eol := "\n"
			if strings.Contains(layout, "\r\n") {
				eol = "\r\n"
			}
			if err != nil || after.Text != "a = 1"+eol+"b = 2"+eol {
				t.Errorf("%q: %q %v", layout, after.Text, err)
			}
		}
	}
}

func TestLayouts(t *testing.T) {
	b := managed(block, "[model_providers.earlier]")
	s := managed(selection, "model_provider = 'earlier'")
	nested := managed(block, "\n"+s+"\n\n[model_providers.earlier]")
	located, err := block.find(nested + "\n")
	if err != nil || located == nil || located.cut(nested+"\n", s) != s+"\n" {
		t.Fatal("nested selection was lost during lift")
	}
	for _, bad := range []string{block.begin + "\n" + selection.begin + "\n" + block.end + "\n" + selection.end,
		selection.begin + "\n" + b + "\n" + selection.end, selection.begin + "\n" + block.begin + "\n" + selection.end + "\n" + block.end} {
		if _, err := Rollback(bad); err != domain.ErrConfigMalformed {
			t.Fatal("bad overlap", bad)
		}
	}

	for _, tc := range []struct {
		in  string
		out string
		b   bool
		s   bool
	}{
		{"", "", false, false}, {"a = 1", "a = 1", false, false},
		{b, "", true, false}, {s, "", false, true},
		{b + "\n\n" + s + "\n", "", true, true}, {s + "\n\n" + b + "\n", "\n", true, true},
		{nested + "\n", "", true, true}, {"a = 1\n" + nested + "\nb = 2\n", "a = 1\nb = 2\n", true, true},
		{"a = 1\n" + b + "\n", "a = 1", true, false},
		{"a = 1\r\n" + b + "\n\nb = 2\n", "a = 1\nb = 2\n", true, false},
		{"a = 1\r\n" + strings.ReplaceAll(b, "\n", "\r\n") + "\r\nb = 2\r\n", "a = 1\r\nb = 2\r\n", true, false},
		{"a = 1\n" + s + "\n[t]\nb = 2\n", "a = 1\n[t]\nb = 2\n", false, true},
	} {
		got, err := Rollback(tc.in)
		if err != nil || got != (Edit{tc.out, tc.b, tc.s}) {
			t.Errorf("%q: %+v, %v", tc.in, got, err)
		}
	}
}

func TestQuotedMarkers(t *testing.T) {
	for _, quote := range []string{"'''", "\"\"\""} {
		for _, m := range []markers{block, selection} {
			owner := "example = " + quote + "\n" + managed(m, "keep = 1") + "\n" + quote
			edit, err := Rollback(owner)
			if err != nil || edit.Text != owner || edit.Block || edit.Selection {
				t.Fatalf("quoted example %q: %+v %v", owner, edit, err)
			}
			edit, err = Rollback(owner + "\n" + managed(m, "remove = 1"))
			if err != nil || edit.Text != owner {
				t.Fatalf("real marker beside example: %q %v", edit.Text, err)
			}
			if _, err := Rollback(strings.TrimSuffix(owner, quote)); err != domain.ErrConfigMalformed {
				t.Fatal("unterminated example accepted")
			}
		}
	}
}
