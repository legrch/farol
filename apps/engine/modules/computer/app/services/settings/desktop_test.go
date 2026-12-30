package settings

import "testing"

func TestMeasuresLeavesAnAbsentWriterAlone(t *testing.T) {
	Measures(nil, true, func() bool { t.Fatal("queried without a writer"); return false })
}
