package check

import "testing"

// The correlation digest covers exactly these JSON names, in this order.
func TestCheckCorrelationIsTheDigestOfTheExactCorrelationJSON(t *testing.T) {
	got, err := CheckCorrelation("parent", "scope", "check", "proof", "runtime")
	want := testDigest(`{"parentOperationId":"parent","scopeDigest":"scope","checkId":"check","goProofDigest":"proof","runtimeId":"runtime"}`)
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	if again, _ := CheckCorrelation("parent", "scope", "", "proof", "runtime"); again == got {
		t.Fatal("the check ID is not covered")
	}
}

// The acknowledgement table of one successful status observation.
func TestObserveStatusAcknowledgesOnlyTheArmedCheckOnItsOwnSocket(t *testing.T) {
	const armed, other = "armed", "other"
	id := func(v string) *string { return &v }
	for _, row := range []struct {
		name          string
		expected, ack string
		send, socket  bool
		query         *string
		acknowledge   bool
		echo          string
	}{
		{"socket nothing armed", "", "", true, true, nil, false, ""},
		{"socket nothing armed exact", "", "", true, true, id(""), false, ""},
		{"socket argument-free before send", armed, "", false, true, nil, false, ""},
		{"socket argument-free after send", armed, "", true, true, nil, true, armed},
		{"socket argument-free already acknowledged", armed, armed, true, true, nil, false, ""},
		{"socket argument-free over another", armed, other, true, true, nil, false, ""},
		{"socket exact before send", armed, "", false, true, id(armed), true, armed},
		{"socket exact again", armed, armed, true, true, id(armed), true, armed},
		{"socket exact over another", armed, other, false, true, id(armed), true, armed},
		{"socket other ID", armed, "", true, true, id(other), false, ""},
		{"host argument-free", armed, armed, true, false, nil, false, ""},
		{"host exact unacknowledged", armed, "", true, false, id(armed), false, ""},
		{"host exact acknowledged", armed, armed, true, false, id(armed), false, armed},
		{"host other acknowledgement", armed, other, true, false, id(other), false, ""},
	} {
		acknowledge, echo := ObserveStatus(row.expected, row.ack, row.send, row.socket, row.query)
		got := ""
		if echo != nil {
			got = *echo
		}
		if acknowledge != row.acknowledge || got != row.echo || (echo == nil) != (row.echo == "") {
			t.Fatal(row.name, acknowledge, got)
		}
	}
}
