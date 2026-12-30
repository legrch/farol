package connection

import "testing"

func TestWindowUsesTheLateConnection(t *testing.T) {
	var owner *Service
	window := Window(func() *Service { return owner })
	owner = serve(t, &world{})
	changed := owner.changed
	window.NotifyMoved()
	select {
	case <-changed:
	default:
		t.Fatal("file change did not wake the current desktop")
	}
}
