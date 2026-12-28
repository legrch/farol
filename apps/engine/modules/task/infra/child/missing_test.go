package child

import "testing"

func TestMissingSeesATypedNil(t *testing.T) {
	var typedNil *childDouble
	var nilMap map[string]int
	var nilFunc func()
	for _, v := range []any{nil, typedNil, nilMap, nilFunc, []int(nil), (chan int)(nil)} {
		if !Missing(v) {
			t.Fatalf("missing value %#v admitted", v)
		}
	}
	if Missing(0) || Missing(&childDouble{}) {
		t.Fatal("present value refused")
	}
}
