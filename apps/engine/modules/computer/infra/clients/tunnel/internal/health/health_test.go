//go:build unix

package health

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/tests/support/tunnelfixture"
)

func report(instance string) string {
	return `{"schema_version":1,"live":true,"ready":true,"snapshot_at":"2026-10-18T12:00:00Z",` +
		`"runtime":{"instance_id":"` + instance + `","started_at":"2026-10-18T11:00:00Z","lifecycle":"running"}}`
}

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
	for path, want := range map[string]bool{
		"/ok":    true,
		"/empty": true,
		"/moved": false,
		"/no":    false,
	} {
		if ProbeReady(context.Background(), server.URL+path) != want {
			t.Errorf("%s", path)
		}
	}
	if followed {
		t.Fatal("followed a redirect")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if ProbeReady(cancelled, server.URL+"/ok") || ProbeReady(context.Background(), ":") {
		t.Fatal("ready without a request")
	}
}

// wireSnapshot is the desktop wire form of a snapshot, as the rows record what
// the TypeScript read and mapping produce. An unnamed field fails the row.
type wireSnapshot struct {
	SnapshotAtMillis       uint64 `json:",string"`
	RuntimeInstanceID      string
	RuntimeStartedAtMillis uint64 `json:",string"`
	RuntimeLifecycle       string
	RuntimeLimited         bool
	Live                   bool
	Ready                  bool
	Truncated              bool
	ControlPlane           *struct {
		Status           string
		State            string
		Limited          bool
		ObservedAtMillis *uint64 `json:",string"`
		Details          *struct {
			LastAttemptMillis     *uint64 `json:",string"`
			LastSuccessMillis     *uint64 `json:",string"`
			LastErrorMillis       *uint64 `json:",string"`
			NextRetryMillis       *uint64 `json:",string"`
			ConsecutiveFailures   uint64  `json:",string"`
			CurrentPollAgeSeconds float64 `json:",string"`
			ConfiguredWaitSeconds float64 `json:",string"`
			EffectiveWaitSeconds  float64 `json:",string"`
			DeadlineSeconds       float64 `json:",string"`
			FailureCategory       *string
			HTTPStatus            *uint64
		}
	}
	ResponseDelivery *struct {
		Status           string
		State            string
		Limited          bool
		ObservedAtMillis *uint64 `json:",string"`
		Details          *struct {
			InProgress          uint64  `json:",string"`
			Attempts            uint64  `json:",string"`
			Retries             uint64  `json:",string"`
			Accepted            uint64  `json:",string"`
			Completed           uint64  `json:",string"`
			TerminalFailures    uint64  `json:",string"`
			LastAcceptedMillis  *uint64 `json:",string"`
			LastCompletedMillis *uint64 `json:",string"`
			LastFailureMillis   *uint64 `json:",string"`
			Disposition         string
			FailureCategory     *string
			HTTPStatus          *uint64
		}
	}
}

func (w *wireSnapshot) detached() *connection.Sample {
	if w == nil {
		return nil
	}
	result := &connection.Sample{
		SnapshotAtMillis:       w.SnapshotAtMillis,
		RuntimeInstanceID:      w.RuntimeInstanceID,
		RuntimeStartedAtMillis: w.RuntimeStartedAtMillis,
		RuntimeLifecycle:       w.RuntimeLifecycle,
		RuntimeLimited:         w.RuntimeLimited,
		Live:                   w.Live,
		Ready:                  w.Ready,
		Truncated:              w.Truncated,
	}
	if poll := w.ControlPlane; poll != nil {
		result.ControlPlane = &connection.ControlPlane{
			Status:           poll.Status,
			State:            poll.State,
			Limited:          poll.Limited,
			ObservedAtMillis: poll.ObservedAtMillis,
			Details:          (*connection.ControlPlaneDetails)(poll.Details),
		}
	}
	if delivery := w.ResponseDelivery; delivery != nil {
		result.ResponseDelivery = &connection.Delivery{
			Status:           delivery.Status,
			State:            delivery.State,
			Limited:          delivery.Limited,
			ObservedAtMillis: delivery.ObservedAtMillis,
			Details:          (*connection.DeliveryDetails)(delivery.Details),
		}
	}
	return result
}

func TestParseHealthMatchesTypeScript(t *testing.T) {
	var rows []struct {
		Name     string
		Body     string
		Snapshot json.RawMessage
	}
	tunnelfixture.Golden(t, "tunnel-health.json", &rows)
	if len(rows) < 200 {
		t.Fatalf("%d rows", len(rows))
	}
	for _, row := range rows {
		var want *wireSnapshot
		decoder := json.NewDecoder(bytes.NewReader(row.Snapshot))
		decoder.DisallowUnknownFields()
		tunnelfixture.Must(t, decoder.Decode(&want))
		if got := parseHealth([]byte(row.Body)); !reflect.DeepEqual(got, want.detached()) {
			encoded, _ := json.Marshal(got)
			t.Errorf("%s: %s, want %s", row.Name, encoded, row.Snapshot)
		}
	}
}

func TestParseHealthRefusesBytesThatAreNotText(t *testing.T) {
	body := report("a")
	if parseHealth([]byte(body)) == nil || parseHealth([]byte(body[:len(body)-1]+",\"x\":\"\xff\"}")) != nil {
		t.Fatal("invalid UTF-8 passed")
	}
}

func TestReadIsBounded(t *testing.T) {
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.String() != "/health?details=true" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	padded := func(size int) string { return report("a") + strings.Repeat(" ", size-len(report("a"))) }
	body = padded(maximumHealthBytes)
	if Read(context.Background(), server.URL) == nil {
		t.Fatal("the largest report was refused")
	}
	body = padded(maximumHealthBytes + 1)
	if Read(context.Background(), server.URL) != nil {
		t.Fatal("an oversized report passed")
	}
	body = report("a")
	if Read(context.Background(), server.URL+"/elsewhere") != nil {
		t.Fatal("a refused request gave a report")
	}
}
