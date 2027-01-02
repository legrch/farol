package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestOneOwnerIsBuiltForOneHost(t *testing.T) {
	s := serve(t)
	if used := s.Use(tunnel.Host{Root: "/other"}); used.Tunnel != nil || used.Code != tunnel.CodeUnusable {
		t.Fatal("an owner that was not built", used.Code)
	}
	first := s.Use(at)
	again := s.Use(at)
	if first.Code != "" || again.Code != "" || first.Tunnel != again.Tunnel || s.builds != 1 {
		t.Fatal(first.Code, again.Code, s.builds)
	}
}
