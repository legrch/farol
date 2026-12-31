package settings

import "testing"

func TestMeasuresLeavesAnAbsentWriterAlone(t *testing.T) {
	(*Capability)(nil).Measure(true, func() bool { t.Fatal("queried without a writer"); return false })
}
