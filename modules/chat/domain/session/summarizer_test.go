package session

import "testing"

func TestAttachSummarizerRows(t *testing.T) {
	for i, row := range checkpointRows(t, "attached") {
		// TypeScript hands the envelope over unvalidated, so the rows do too.
		var s schema
		envelope := s.envelope(parsed(t, row["envelope"]))
		if s.invalid {
			t.Fatalf("%d: base envelope", i)
		}
		kept := string(Encode(envelope.Value()))
		attached, err := AttachSummarizer(envelope, parsed(t, row["summarizer"]), 256*1024)
		spelled(t, str(row["envelope"])+" + "+str(row["summarizer"]), row["verdict"], attached.Value(), err)
		if string(Encode(envelope.Value())) != kept {
			t.Errorf("%d: the given envelope changed", i)
		}
	}
}
