//go:build darwin

package mutation

import "testing"

func TestRankPutsChildrenBeforeParents(t *testing.T) {
	if rank(retainInfo{retainRecord: retainRecord{kind: retainChild}}) >= rank(retainInfo{}) {
		t.Fatal("a child must be removed before its parent")
	}
}
