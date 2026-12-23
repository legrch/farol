//go:build unix

package tunnel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbeReadyAcceptsOnlyADirectSuccess(t *testing.T) {
	followed := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
		case "/empty":
			w.WriteHeader(http.StatusNoContent)
		case "/moved":
			http.Redirect(w, r, "/followed", http.StatusFound)
		case "/followed":
			followed = true
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	for path, want := range map[string]bool{"/ok": true, "/empty": true, "/moved": false, "/no": false} {
		if probeReady(context.Background(), server.URL+path) != want {
			t.Errorf("%s", path)
		}
	}
	if followed {
		t.Fatal("followed a redirect")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if probeReady(cancelled, server.URL+"/ok") || probeReady(context.Background(), ":") {
		t.Fatal("ready without a request")
	}
}
