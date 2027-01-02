package scan

import (
	"strings"
	"testing"

	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestInputPureExpression(t *testing.T) {
	for _, pattern := range []string{"Markdown", "^# (Known|Today)", "(?i)note", `[Ж🌊]+`, "a.*b"} {
		if _, err := SearchExpression(pattern); err != nil {
			t.Fatalf("valid expression %q: %v", pattern, err)
		}
	}
	for _, pattern := range []string{"", "[", `(?=secret)`, `(a)\1`, `\w+`, `\bnote\b`, `(a+)+`, `a+b+`, `(ab|cd)+`, `https?|ftp`, `(async |export )?function`, `(?U)a+`, `\x{41}`, string([]byte{255}), strings.Repeat("🌊", 2049)} {
		_, err := SearchExpression(pattern)
		rootfixture.Code(t, err, "WORKSPACE_INVALID_REQUEST")
	}
}
