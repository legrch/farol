package connector

import "testing"

func TestTheParentIsWhereMacOSEnginesListen(t *testing.T) {
	if connectorParent != "/private/tmp" || !qualifiedParent() {
		t.Fatal("the rule changed")
	}
}
