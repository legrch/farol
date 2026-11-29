package process

import "testing"

func TestSelectionReturnsImmutableCorrelationAndZeroForNil(t *testing.T) {
	var nilClient *Client
	if nilClient.Selection() != (Selection{}) {
		t.Fatal("nil client exposed a selection")
	}
	want := Selection{"operation", "runtime", "session", "model-a", "authority-correlation"}
	c := &Client{selected: want}
	got := c.Selection()
	got.OperationID = "mutated"
	if c.Selection() != want {
		t.Fatal("returned copy changed the client's selection")
	}
}
