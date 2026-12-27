package updater

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
)

// Admission is built only over this package's own route set and lease.
func TestCustodyAdmitsOnlyItsOwnRoutesAndLease(t *testing.T) {
	until := time.Now().Add(time.Second)
	var c Custody
	for name, admit := range map[string]func() (any, error){
		"closed-foreign-files": func() (any, error) {
			return c.AdmitClosed(foreignFiles{}, lease{}, release.HelperRequest{}, []byte("x"), until)
		},
		"closed-foreign-lease": func() (any, error) {
			return c.AdmitClosed(Files{}, struct{ client.UpdaterLease }{}, release.HelperRequest{}, []byte("x"), until)
		},
		"closed-nil-lease": func() (any, error) {
			return c.AdmitClosed(Files{}, nil, release.HelperRequest{}, []byte("x"), until)
		},
		"live-foreign-files": func() (any, error) {
			return c.AdmitLive(foreignFiles{}, release.HelperRequest{}, []byte("x"), until)
		},
	} {
		admission, err := admit()
		if err == nil || !strings.Contains(err.Error(), "release_closed_helper_refused_or_unknown") {
			t.Fatalf("%s: accepted (%v)", name, err)
		}
		switch a := admission.(type) {
		case client.UpdaterAdmission:
			if a != nil {
				t.Fatalf("%s: an admission beside the refusal", name)
			}
		case client.UpdaterLiveAdmission:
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
	r := release.HelperRequest{Home: t.TempDir(), OperationID: strings.Repeat("1", 32), InstallLocation: &location}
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
	if _, ok := err.(*route.Error); !ok {
		t.Fatalf("not the route owner's refusal: %#v", err)
	}
}

// Self is this very process with a probe bound to it (darwin only).
func TestCustodySelfIsThisProcess(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("process observation reads libproc; the boot test it came from was darwin-only")
	}
	pid, probe, err := Custody{}.Self()
	if err != nil || pid != os.Getpid() || probe == nil {
		t.Fatal(pid, probe, err)
	}
	observation, err := probe.Observe(context.Background(), time.Now().Add(5*time.Second))
	if joined := probe.Join(); err != nil || joined != nil || observation.Presence != client.ProcessPresent || observation.Start == "" {
		t.Fatal(observation, err, joined)
	}
}
