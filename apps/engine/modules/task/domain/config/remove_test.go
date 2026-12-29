package config

import (
	"fmt"
	"strings"
	"testing"
)

func TestRedaction(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"inline table", "model_providers.farol = { experimental_bearer_token = \"fixture-token\" }", "model_providers.farol = { experimental_bearer_token = \"<redacted: Farol Model token>\" }"},
		{"nested inline table", "model_providers = { farol = { experimental_bearer_token = \"fixture-token\" } }", "model_providers = { farol = { experimental_bearer_token = \"<redacted: Farol Model token>\" } }"},
		{"dotted key", "model_providers.farol.experimental_bearer_token = \"fixture-token\"", "model_providers.farol.experimental_bearer_token = \"<redacted: Farol Model token>\""},
		{"double-quoted key", "\"experimental_bearer_token\" = \"fixture-token\"", "\"experimental_bearer_token\" = \"<redacted: Farol Model token>\""},
		{"single-quoted key", "'experimental_bearer_token' = \"fixture-token\"", "'experimental_bearer_token' = \"<redacted: Farol Model token>\""},
		{"quoted key inside a dotted path", "model_providers.farol.\"experimental_bearer_token\" = \"fixture-token\"", "model_providers.farol.\"experimental_bearer_token\" = \"<redacted: Farol Model token>\""},
		{"single-quoted literal value", "a = { experimental_bearer_token = 'fixture-token' }", "a = { experimental_bearer_token = \"<redacted: Farol Model token>\" }"},
		{"escaped quote in a basic string", "a = { experimental_bearer_token = \"fixture\\\"-token\" }", "a = { experimental_bearer_token = \"<redacted: Farol Model token>\" }"},
		{"diff prefix", "+ model_providers.farol = { experimental_bearer_token = \"fixture-token\" }", "+ model_providers.farol = { experimental_bearer_token = \"<redacted: Farol Model token>\" }"},
		{"escaped spelling of the key", "a = { \"experimental\\u005fbearer_token\" = \"fixture-token\" }", "a = { \"experimental\\u005fbearer_token\" = \"<redacted: Farol Model token>\" }"},
		{"multi-line string", "experimental_bearer_token = \"\"\"\n fixture-token\n\"\"\"", "experimental_bearer_token = \"<redacted: Farol Model token>\""},
		{"undelimited value", "experimental_bearer_token = fixture-token", "experimental_bearer_token = \"<redacted: Farol Model token>\""},
		{"an escaped key with an undelimited value", "a = { \"experimental\\u005fbearer_token\" = fixture-token }", "a = { \"experimental\\u005fbearer_token\" = \"<redacted: Farol Model token>\""},
		{"an escaped key with an unterminated value", "\"experimental\\u005fbearer_token\" = \"fixture-token", "\"experimental\\u005fbearer_token\" = \"<redacted: Farol Model token>\""},
		{"an unterminated triple-quoted value", "experimental_bearer_token = \"\"\"fixture-token\nmore-fixture-token\nb = 2", "experimental_bearer_token = \"<redacted: Farol Model token>\""},
		{"an unterminated triple-quoted literal value", "experimental_bearer_token = '''fixture-token\nb = 2", "experimental_bearer_token = \"<redacted: Farol Model token>\""},
		{"a token after an unterminated basic string ending in a backslash", "note = \"unfinished\\\nexperimental_bearer_token = \"fixture-token\"\n[t]", "note = \"unfinished\\\nexperimental_bearer_token = \"<redacted: Farol Model token>\"\n[t]"},
		{"an unterminated literal value", "experimental_bearer_token = 'fixture-token", "experimental_bearer_token = \"<redacted: Farol Model token>\""},
		{"a multi-line array", "experimental_bearer_token = [\n  \"fixture-mark-value\",\n  \"more-fixture\"\n]\nafter = 1\n", "experimental_bearer_token = \"<redacted: Farol Model token>\"\nafter = 1\n"},
		{"a multi-line inline table", "experimental_bearer_token = {\n  a = \"fixture-mark-value\"\n}\nafter = 1\n", "experimental_bearer_token = \"<redacted: Farol Model token>\"\nafter = 1\n"},
		{"an array holding a string with a closing bracket", "experimental_bearer_token = [\n  \"fixture]-mark-value\",\n  \"x\"\n]\nafter = 1\n", "experimental_bearer_token = \"<redacted: Farol Model token>\"\nafter = 1\n"},
		{"an array holding a comment with a closing bracket", "experimental_bearer_token = [ # ]\n  \"fixture-mark-value\"\n]\nafter = 1\n", "experimental_bearer_token = \"<redacted: Farol Model token>\"\nafter = 1\n"},
		{"nested arrays", "experimental_bearer_token = [[1], [\"fixture-mark-value\"]]\nafter = 1\n", "experimental_bearer_token = \"<redacted: Farol Model token>\"\nafter = 1\n"},
		{"an unclosed array", "experimental_bearer_token = [\n  \"fixture-mark-value\"\nafter = 1\n", "experimental_bearer_token = \"<redacted: Farol Model token>\""},
	} {
		if got := redact(tc.in); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSpellings(t *testing.T) {
	keys := []string{"experimental_bearer_token", "\"experimental_bearer_token\"", "'experimental_bearer_token'", "\"experimental\\u005fbearer_token\"", "\"experimental_bearer\\U0000005ftoken\"", "model_providers.farol.experimental_bearer_token", "model_providers.farol.\"experimental_bearer_token\""}
	values := []string{"\"fixture-mark-value\"", "'fixture-mark-value'", "\"fixture-\\\"mark-value\"", "\"\"\"\nfixture-mark-value\n\"\"\"", "\"\"\"fixture-mark-value\nsecond-fixture-mark-value\"\"\"", "'''\nfixture-mark-value\n'''", "fixture-mark-value", "\"fixture-mark-value", "'fixture-mark-value", "\"\"\"fixture-mark-value", "'''fixture-mark-value"}
	wrappers := []string{"%s", "# experimental_bearer_token = \"\"\"\n%s", "{ note = \"experimental_bearer_token = \", %s }", "note = '''\nexperimental_bearer_token = \"\n'''\n%s", "{ %s }", "{ farol = { %s, x = 1 } }", "# note\n%s\nafter = 1"}
	mark := "fixture-mark-value"
	for _, name := range keys {
		for _, value := range values {
			for _, wrap := range wrappers {
				raw := fmt.Sprintf(wrap, name+" = "+value)
				got := redact(raw)
				if got == raw {
					t.Fatalf("unchanged %q", raw)
				}
				for i := 0; i+4 <= len(mark); i++ {
					if strings.Contains(got, mark[i:i+4]) {
						t.Fatalf("partial literal in %q", got)
					}
				}
			}
		}
	}
}

func TestBoundaries(t *testing.T) {
	const label = "\"" + placeholder + "\""
	for _, input := range []string{"[\n}\n\"fixture\"\n[other]\nx=1", "{ a=1 ]\n\"fixture\"", "[ [ } ]\n\"fixture\" ]\n"} {
		if got := redact(key + " = " + input); got != key+" = "+label {
			t.Fatal(got)
		}
	}
	for _, raw := range []string{"a = 1", "env_key = \"FAROL_TOKEN\"\nname = \"farol\"",
		"a = \"" + key + " = x\" # " + key + " = y", key + " = # note", key + " = \r\n", key + " ="} {
		if redact(raw) != raw {
			t.Error(raw)
		}
	}
	for _, quote := range []string{"\"\"\"", "'" + "''"} {
		if got := redact("a = 1\nnote = " + quote + "open\n" + key + " = 1"); got != "a = 1\nnote = "+withheld {
			t.Error(got)
		}
	}
	for _, value := range []string{"\"a\\\"b\"", "'a'", "\"\"\"\nfixture\n\"quoted\" \\\"\"\"\n\"\"\""} {
		if got := redact("+" + key + " = " + value + "\n-after = 1"); got != "+"+key+" = "+label+"\n-after = 1" {
			t.Error(got)
		}
	}
	a, b := key+" = 'a'", key+" = 'b'"
	if got := redact(a + "\n" + b + "\n" + a); got != key+" = "+label+"\n"+key+" = \""+strings.TrimSuffix(placeholder, ">")+" #2>\"\n"+key+" = "+label {
		t.Error(got)
	}
}

func TestBackups(t *testing.T) {
	raw := key + " = \"fixture\""
	body := "# " + key + " = \"\"\"\n" + key + " = \"\"\"\nfixture\n\"\"\"\nafter = 1"
	want := "# " + key + " = \"\"\"\n" + key + " = \"" + placeholder + "\"\nafter = 1"
	if got := Clean(raw + "\n" + managed(block, body) + "\n" + raw); got != raw+"\n"+managed(block, want)+"\n"+raw {
		t.Fatal(got)
	}
	if Clean(raw) != raw || Clean(block.begin+"\n"+raw) != block.begin+"\n"+raw {
		t.Fatal("owner text changed")
	}
}
