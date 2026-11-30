//go:build darwin

package mutation

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestClosedUnderRefusesALinkAcrossTheDeletionOrToAMissingKey(t *testing.T) {
	live := map[string]unix.Stat_t{"a": {}, "b": {}, "c": {}}
	set := &retainSet{infos: map[string]retainInfo{
		"a": {retainRecord: retainRecord{links: []string{"b"}}},
		"b": {retainRecord: retainRecord{links: []string{"a"}}},
		"c": {},
	}}
	if !closedUnder(set, live, map[string]bool{"a": true, "b": true}) {
		t.Fatal("a whole group deleted must be closed")
	}
	if closedUnder(set, live, map[string]bool{"a": true}) {
		t.Fatal("half a group deleted must not be closed")
	}
	set.infos["c"] = retainInfo{retainRecord: retainRecord{links: []string{"missing"}}}
	if closedUnder(set, live, nil) {
		t.Fatal("a link to a missing key must not be closed")
	}
	delete(set.infos, "c")
	if closedUnder(set, live, nil) {
		t.Fatal("a live record nobody decoded must not be closed")
	}
}

func TestOrEmptyNeverReturnsNil(t *testing.T) {
	if orEmpty(nil) == nil || len(orEmpty([]string{"x"})) != 1 {
		t.Fatal("orEmpty")
	}
}
