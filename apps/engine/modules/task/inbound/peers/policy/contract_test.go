package policy_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	contract "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/policy"
	native "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
)

const catalogueConfig = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"z","models":{"z":{"model":"present","defaultEffort":"high"},"a":{"model":"missing"},"b":{"model":"present"}}}}}`

func newPolicy() *contract.Contract {
	return contract.New(app.New(native.JSONDecoder{}, native.SHA256Digester{}, []string{"codex"}))
}

func TestResolvePublishesSelectionOnlyWhenReady(t *testing.T) {
	ready, err := newPolicy().Resolve(context.Background(), contract.Request{Config: []byte(catalogueConfig), Selection: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	selected := ready.Selection
	if ready.Status != "ready" || len(ready.ConfigSHA256) != 64 || selected == nil || selected.Harness != "codex" || selected.ModelAlias != "z" || selected.Model != "present" || selected.Effort == nil || *selected.Effort != "high" {
		t.Fatalf("ready view %+v %+v", ready, selected)
	}
	refused, err := newPolicy().Resolve(context.Background(), contract.Request{Config: []byte(catalogueConfig), Selection: []byte(`{"model":"absent"}`)})
	if err != nil || refused.Status != "model-missing" || refused.Selection != nil || refused.ConfigSHA256 != "" {
		t.Fatalf("refused view %+v, %v", refused, err)
	}
}

type cancellingDigester struct{ cancel context.CancelFunc }

func (d cancellingDigester) Digest(p client.TaskModelPolicy) (string, error) {
	d.cancel()
	return native.SHA256Digester{}.Digest(p)
}

func TestResolveWithoutOwnerOrLiveContextIsUnavailable(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, call := range map[string]func() (*contract.Response, error){
		"no service": func() (*contract.Response, error) {
			return contract.New(nil).Resolve(context.Background(), contract.Request{})
		},
		"canceled during resolution": func() (*contract.Response, error) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			service := app.New(native.JSONDecoder{}, cancellingDigester{cancel}, []string{"codex"})
			return contract.New(service).Resolve(ctx, contract.Request{Config: []byte(catalogueConfig), Selection: []byte(`{}`)})
		},
		"canceled": func() (*contract.Response, error) {
			return newPolicy().Resolve(canceled, contract.Request{Config: []byte(catalogueConfig), Selection: []byte(`{}`)})
		},
	} {
		out, err := call()
		var failure *contract.Failure
		if out != nil || !errors.As(err, &failure) || failure.Error() != "TASK_MODEL_POLICY_UNAVAILABLE" {
			t.Errorf("%s: %+v, %v", name, out, err)
		}
	}
}

func TestTypedNilServiceIsUnavailable(t *testing.T) {
	var missing *app.Service
	out, err := contract.New(missing).Resolve(context.Background(), contract.Request{Config: []byte(catalogueConfig), Selection: []byte(`{}`)})
	var failure *contract.Failure
	if out != nil || !errors.As(err, &failure) || failure.Code != "TASK_MODEL_POLICY_UNAVAILABLE" {
		t.Fatalf("%+v %v", out, err)
	}
}

// retaining keeps what each call gave and answered, as a service that holds on
// to its values would.
type retaining struct {
	query  app.ResolveQuery
	effort string
}

func (r *retaining) Resolve(_ context.Context, query app.ResolveQuery) (*app.ResolveResult, error) {
	r.query = query
	return &app.ResolveResult{Status: app.Ready, ConfigSHA256: strings.Repeat("a", 64), Selection: &app.Selection{Harness: "codex", ModelAlias: "z", Model: "present", Effort: &r.effort}}, nil
}

func TestCallerBytesDoNotReachWhatTheServiceHolds(t *testing.T) {
	held := &retaining{}
	config, selection := []byte("config"), []byte("selection")
	if _, err := contract.New(held).Resolve(context.Background(), contract.Request{Config: config, Selection: selection}); err != nil {
		t.Fatal(err)
	}
	config[0], selection[0] = 'x', 'x'
	if string(held.query.Config) != "config" || string(held.query.Selection) != "selection" {
		t.Fatalf("held %q %q", held.query.Config, held.query.Selection)
	}
}

func TestChangedResponsesDoNotReachWhatTheServiceHolds(t *testing.T) {
	held := &retaining{effort: "high"}
	resolved, err := contract.New(held).Resolve(context.Background(), contract.Request{})
	if err != nil {
		t.Fatal(err)
	}
	*resolved.Selection.Effort = "changed"
	if held.effort != "high" {
		t.Fatalf("held %q", held.effort)
	}
}

// A value beyond the service's limit is refused by its length, so the contract
// does not copy it first.
func TestOversizedValuesAreNotCopied(t *testing.T) {
	config, selection := make([]byte, app.MaxPolicyBytes+1), make([]byte, app.MaxSelectionBytes+1)
	held := &retaining{}
	_, _ = contract.New(held).Resolve(context.Background(), contract.Request{Config: config, Selection: selection})
	if &held.query.Config[0] != &config[0] || &held.query.Selection[0] != &selection[0] {
		t.Fatal("an oversized request was copied")
	}
}
