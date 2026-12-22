package policy_test

import (
	"context"
	"errors"
	"testing"

	app "github.com/legrch/farol/modules/task/app/services/policy"
	contract "github.com/legrch/farol/modules/task/contracts/policy"
	native "github.com/legrch/farol/modules/task/infra/policy"
)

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

func (d cancellingDigester) Digest(raw []byte) (string, error) {
	d.cancel()
	return native.SHA256Digester{}.Digest(raw)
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
