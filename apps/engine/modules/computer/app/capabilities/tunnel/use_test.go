package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestOneOwnerIsBuiltForOneHost(t *testing.T) {
	s := serve(t)
	if owner, code := s.Use(tunnel.Host{Root: "/other"}); owner != nil || code != tunnel.CodeUnusable {
		t.Fatal("an owner that was not built", code)
	}
	first, code := s.Use(at)
	again, repeated := s.Use(at)
	if code != "" || repeated != "" || first != again || s.builds != 1 {
		t.Fatal(code, repeated, s.builds)
	}
}
