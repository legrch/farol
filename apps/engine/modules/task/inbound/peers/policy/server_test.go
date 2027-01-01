package policy_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	policysvc "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
	policyapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/policy"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
)

const catalogueConfig = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"z","models":{"z":{"model":"present","defaultEffort":"high"},"a":{"model":"missing"},"b":{"model":"present"}}}}}`

func newPolicy() *policyapi.Server {
	saved := policycap.New(policycap.Deps{Decoder: policyclient.JSONDecoder{}, Digester: policyclient.SHA256Digester{}, Supported: []string{"codex"}})
	return policyapi.New(policysvc.New(policysvc.Deps{Policy: saved}))
}

func TestResolvePublishesSelectionOnlyWhenReady(t *testing.T) {
	ready, err := newPolicy().Resolve(context.Background(), policyapi.Request{Config: []byte(catalogueConfig), Selection: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	selected := ready.Selection
	if ready.Status != "ready" || len(ready.ConfigSHA256) != 64 || selected == nil || selected.Harness != "codex" || selected.ModelAlias != "z" || selected.Model != "present" || selected.Effort == nil || *selected.Effort != "high" {
		t.Fatalf("ready view %+v %+v", ready, selected)
	}
	refused, err := newPolicy().Resolve(context.Background(), policyapi.Request{Config: []byte(catalogueConfig), Selection: []byte(`{"model":"absent"}`)})
	if err != nil || refused.Status != "model-missing" || refused.Selection != nil || refused.ConfigSHA256 != "" {
		t.Fatalf("refused view %+v, %v", refused, err)
	}
}

type cancellingDigester struct{ cancel context.CancelFunc }

func (d cancellingDigester) Digest(p policy.Policy) (string, error) {
	d.cancel()
	return policyclient.SHA256Digester{}.Digest(p)
}

func TestResolveWithoutOwnerOrLiveContextIsUnavailable(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, call := range map[string]func() (*policyapi.Response, error){
		"no service": func() (*policyapi.Response, error) {
			return policyapi.New(nil).Resolve(context.Background(), policyapi.Request{})
		},
		"canceled during resolution": func() (*policyapi.Response, error) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			service := policysvc.New(policysvc.Deps{Policy: policycap.New(policycap.Deps{Decoder: policyclient.JSONDecoder{}, Digester: cancellingDigester{cancel}, Supported: []string{"codex"}}), Catalogue: policyclient.JSONDecoder{}})
			return policyapi.New(service).Resolve(ctx, policyapi.Request{Config: []byte(catalogueConfig), Selection: []byte(`{}`)})
		},
		"canceled": func() (*policyapi.Response, error) {
			return newPolicy().Resolve(canceled, policyapi.Request{Config: []byte(catalogueConfig), Selection: []byte(`{}`)})
		},
	} {
		out, err := call()
		if out != nil || !errors.Is(err, policyapi.ErrUnavailable) || err.Error() != "TASK_MODEL_POLICY_UNAVAILABLE" {
			t.Errorf("%s: %+v, %v", name, out, err)
		}
	}
}

func TestTypedNilServiceIsUnavailable(t *testing.T) {
	var missing *policysvc.Service
	out, err := policyapi.New(missing).Resolve(context.Background(), policyapi.Request{Config: []byte(catalogueConfig), Selection: []byte(`{}`)})
	if out != nil || !errors.Is(err, policyapi.ErrUnavailable) {
		t.Fatalf("%+v %v", out, err)
	}
}

// retaining keeps what each call gave and answered, as a service that holds on
// to its values would.
type retaining struct {
	query  policysvc.ResolveQuery
	effort string
}

func (r *retaining) Resolve(_ context.Context, query policysvc.ResolveQuery) (*policysvc.ResolveResult, error) {
	r.query = query
	return &policysvc.ResolveResult{Status: policy.Ready, ConfigSHA256: strings.Repeat("a", 64), Selection: &policy.Selection{Harness: "codex", ModelAlias: "z", Model: "present", Effort: &r.effort}}, nil
}

func TestCallerBytesDoNotReachWhatTheServiceHolds(t *testing.T) {
	held := &retaining{}
	config, selection := []byte("config"), []byte("selection")
	if _, err := policyapi.New(held).Resolve(context.Background(), policyapi.Request{Config: config, Selection: selection}); err != nil {
		t.Fatal(err)
	}
	config[0], selection[0] = 'x', 'x'
	if string(held.query.Config) != "config" || string(held.query.Selection) != "selection" {
		t.Fatalf("held %q %q", held.query.Config, held.query.Selection)
	}
}

func TestChangedResponsesDoNotReachWhatTheServiceHolds(t *testing.T) {
	held := &retaining{effort: "high"}
	resolved, err := policyapi.New(held).Resolve(context.Background(), policyapi.Request{})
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
	config, selection := make([]byte, policy.MaxPolicyBytes+1), make([]byte, policy.MaxSelectionBytes+1)
	held := &retaining{}
	_, _ = policyapi.New(held).Resolve(context.Background(), policyapi.Request{Config: config, Selection: selection})
	if &held.query.Config[0] != &config[0] || &held.query.Selection[0] != &selection[0] {
		t.Fatal("an oversized request was copied")
	}
}
