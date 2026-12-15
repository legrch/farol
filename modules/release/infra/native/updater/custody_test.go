package updater

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/release/app/port"
	"github.com/legrch/farol/modules/release/infra/native/helperroutes"
)

// Admission is built only over this package's own route set and lease.
func TestCustodyAdmitsOnlyItsOwnRoutesAndLease(t *testing.T) {
	until := time.Now().Add(time.Second)
	var c Custody
	for name, admit := range map[string]func() (any, error){
		"closed-foreign-files": func() (any, error) {
			return c.AdmitClosed(foreignFiles{}, lease{}, port.HelperRequest{}, []byte("x"), until)
		},
		"closed-foreign-lease": func() (any, error) {
			return c.AdmitClosed(Files{}, struct{ port.UpdaterLease }{}, port.HelperRequest{}, []byte("x"), until)
		},
		"closed-nil-lease": func() (any, error) {
			return c.AdmitClosed(Files{}, nil, port.HelperRequest{}, []byte("x"), until)
		},
		"live-foreign-files": func() (any, error) {
			return c.AdmitLive(foreignFiles{}, port.HelperRequest{}, []byte("x"), until)
		},
	} {
		admission, err := admit()
		if err == nil || !strings.Contains(err.Error(), "release_closed_helper_refused_or_unknown") {
			t.Fatalf("%s: accepted (%v)", name, err)
		}
		switch a := admission.(type) {
		case port.UpdaterAdmission:
			if a != nil {
				t.Fatalf("%s: an admission beside the refusal", name)
			}
		case port.UpdaterLiveAdmission:
			if a != nil {
				t.Fatalf("%s: an admission beside the refusal", name)
			}
		}
	}
}

// Routes are opened only on darwin, and only over the request's existing
// operation; a missing one is the route owner's own refusal.
func TestCustodyOpensOnlyExistingRoutes(t *testing.T) {
	location := "legacy"
	r := port.HelperRequest{Home: t.TempDir(), OperationID: strings.Repeat("1", 32), InstallLocation: &location}
	routes, err := Custody{}.Open(context.Background(), r, time.Now().Add(time.Second))
	if routes != nil || err == nil {
		t.Fatal("routes opened over a disposable home without an operation", routes, err)
	}
	if runtime.GOOS != "darwin" {
		if !strings.Contains(err.Error(), "release_closed_helper_refused_or_unknown") {
			t.Fatal("a non-darwin open reached the route owner", err)
		}
		return
	}
	if _, ok := err.(*helperroutes.Error); !ok {
		t.Fatalf("not the route owner's refusal: %#v", err)
	}
}
