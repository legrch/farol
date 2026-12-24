package route

import (
	"fmt"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestASummaryAndATurnOfOneThreadNeverOverlap(t *testing.T) {
	h := newHarness(t)
	taken := decode[wire.ChatRouteSummary](h, "summarize", `{"thread":"t"}`)
	h.expect("summarize", `{"thread":"t"}`, "refused FAROL_COMPACTION_TURN_ACTIVE")
	h.expect("summarized", fmt.Sprintf(`{"thread":"t","summary":%q}`, taken.Summary), `{}`)
	h.admitted("t", "a")
	h.expect("summarize", `{"thread":"t"}`, "refused FAROL_COMPACTION_TURN_ACTIVE")
}
