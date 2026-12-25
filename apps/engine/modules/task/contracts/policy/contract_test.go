package policy_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	contract "github.com/legrch/farol/apps/engine/modules/task/contracts/policy"
	native "github.com/legrch/farol/apps/engine/modules/task/infra/policy"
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
	query     app.ResolveQuery
	described app.DescribeQuery
	effort    string
	view      *app.DescribeResult
}

func (r *retaining) Resolve(_ context.Context, query app.ResolveQuery) (*app.ResolveResult, error) {
	r.query = query
	return &app.ResolveResult{Status: app.Ready, ConfigSHA256: strings.Repeat("a", 64), Selection: &app.Selection{Harness: "codex", ModelAlias: "z", Model: "present", Effort: &r.effort}}, nil
}

func (r *retaining) Describe(_ context.Context, query app.DescribeQuery) (*app.DescribeResult, error) {
	r.described = query
	return r.view, nil
}

func TestCallerBytesDoNotReachWhatTheServiceHolds(t *testing.T) {
	held := &retaining{}
	config, selection, catalogue := []byte("config"), []byte("selection"), []byte("catalogue")
	if _, err := contract.New(held).Resolve(context.Background(), contract.Request{Config: config, Selection: selection}); err != nil {
		t.Fatal(err)
	}
	config[0], selection[0] = 'x', 'x'
	if string(held.query.Config) != "config" || string(held.query.Selection) != "selection" {
		t.Fatalf("held %q %q", held.query.Config, held.query.Selection)
	}
	config[0] = 'c'
	contract.NewCatalogue(held).Describe(context.Background(), contract.CatalogueRequest{Config: config, Catalogue: catalogue, Harness: "codex"})
	config[0], catalogue[0] = 'x', 'x'
	if string(held.described.Config) != "config" || string(held.described.Catalogue) != "catalogue" || held.described.Harness != "codex" {
		t.Fatalf("held %q %q %q", held.described.Config, held.described.Catalogue, held.described.Harness)
	}
}

func TestChangedResponsesDoNotReachWhatTheServiceHolds(t *testing.T) {
	configError, effort, available := "config-error", "high", true
	held := &retaining{effort: "high", view: &app.DescribeResult{Harness: "codex", ConfigError: &configError,
		Catalogue:  client.TaskRuntimeCatalogue{Status: "ready", Models: []client.TaskRuntimeModel{{ID: "one", SupportedEfforts: []string{"high"}, DefaultEffort: &effort}}},
		Configured: []app.ConfiguredModel{{Alias: "z", DefaultEffort: &effort, EffortAvailable: &available}}}}
	resolved, err := contract.New(held).Resolve(context.Background(), contract.Request{})
	if err != nil {
		t.Fatal(err)
	}
	*resolved.Selection.Effort = "changed"
	described, err := contract.NewCatalogue(held).Describe(context.Background(), contract.CatalogueRequest{Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	*described.ConfigError = "changed"
	*described.Configured[0].DefaultEffort = "changed"
	*described.Configured[0].EffortAvailable = false
	*described.Catalogue.Models[0].DefaultEffort = "changed"
	described.Catalogue.Models[0].SupportedEfforts[0] = "changed"
	if held.effort != "high" || configError != "config-error" || effort != "high" || !available || held.view.Catalogue.Models[0].SupportedEfforts[0] != "high" {
		t.Fatalf("held %q %q %q %v %+v", held.effort, configError, effort, available, held.view.Catalogue.Models[0])
	}
}

// A value beyond the service's limit is refused by its length, so the contract
// does not copy it first.
func TestOversizedValuesAreNotCopied(t *testing.T) {
	config, selection, catalogue := make([]byte, app.MaxPolicyBytes+1), make([]byte, app.MaxSelectionBytes+1), make([]byte, app.MaxCatalogueBytes+1)
	held := &retaining{}
	_, _ = contract.New(held).Resolve(context.Background(), contract.Request{Config: config, Selection: selection})
	if &held.query.Config[0] != &config[0] || &held.query.Selection[0] != &selection[0] {
		t.Fatal("an oversized request was copied")
	}
	_, _ = contract.NewCatalogue(held).Describe(context.Background(), contract.CatalogueRequest{Config: config, Catalogue: catalogue})
	if &held.described.Config[0] != &config[0] || &held.described.Catalogue[0] != &catalogue[0] {
		t.Fatal("an oversized catalogue was copied")
	}
}
