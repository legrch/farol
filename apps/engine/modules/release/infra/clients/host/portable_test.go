//go:build !(linux && farol_linux_desk)

package host

import (
	"errors"
	"net"
	"net/http"
	"testing"
)

func TestAProductAsksTheNetwork(t *testing.T) {
	refused := errors.New("no network here")
	dialed := 0
	transport := &http.Transport{Dial: func(string, string) (net.Conn, error) { dialed++; return nil, refused }}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.invalid/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sender(transport)(request); !errors.Is(err, refused) || dialed != 1 {
		t.Fatalf("%v after %d connections", err, dialed)
	}
}
