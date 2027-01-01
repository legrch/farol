package execution

import "testing"

func TestNativeBelongsToOneRoute(t *testing.T) {
	files := &routeWorkspace{}
	route := &Capability{native: files}
	if route.Native() != files || (&Capability{}).Native() != nil {
		t.Fatal("wrong native workspace")
	}
}
