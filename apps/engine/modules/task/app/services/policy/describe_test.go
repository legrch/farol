package policy

import (
	"context"
	"errors"
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

type cataloguePolicyStub struct {
	policy *policy.Policy
}

func (d cataloguePolicyStub) FindPolicy(raw []byte) (*policy.Policy, error) {
	if len(raw) > 0 {
		raw[0] = 'x'
	}
	return d.policy, nil
}
func (d cataloguePolicyStub) DecodeSelection([]byte) (policy.Request, error) {
	return policy.Request{}, nil
}

type catalogueDecoderStub struct {
	catalogue codex.RuntimeCatalogue
	order     []string
	orderErr  error
}

func (d catalogueDecoderStub) DecodeCatalogue(raw []byte) (codex.RuntimeCatalogue, error) {
	if len(raw) > 0 {
		raw[0] = 'x'
	}
	return d.catalogue, nil
}
func (d catalogueDecoderStub) ModelOrder(input clientport.ModelOrderParams) ([]string, error) {
	raw := input.ConfigJSON

	if len(raw) > 0 {
		raw[0] = 'x'
	}
	return d.order, d.orderErr
}
func described(d clientport.TaskModelPolicyDecoder, config []byte, harness string, catalogue []byte, decoder clientport.TaskModelCatalogueDecoder) (*DescribeResult, error) {
	return New(Deps{
		Policy:    policycap.New(policycap.Deps{Decoder: d}),
		Catalogue: decoder,
	}).Describe(context.Background(), DescribeQuery{
		Config:    config,
		Harness:   harness,
		Catalogue: catalogue,
	})
}
func catalogueFixture() (*policy.Policy, *catalogueDecoderStub) {
	effort := "high"
	configured := &policy.Policy{
		DefaultHarness: "codex",
		Harnesses: map[string]policy.Harness{"codex": {
			DefaultModel: "alias",
			Models: map[string]policy.Model{"alias": {
				Model:         "runtime",
				DefaultEffort: &effort,
			}},
		}},
	}
	observedEffort := "low"
	decoder := &catalogueDecoderStub{
		catalogue: codex.RuntimeCatalogue{
			Status: "ready",
			Source: "model/list",
			Scope:  "test",
			Models: []codex.RuntimeModel{{
				ID:               "one",
				Model:            "runtime",
				SupportedEfforts: []string{"high"},
				DefaultEffort:    &observedEffort,
			}},
		},
		order: []string{"alias"},
	}
	return configured, decoder
}
func TestCatalogueDefensiveCopies(t *testing.T) {
	configured, decoder := catalogueFixture()
	service := cataloguePolicyStub{configured}
	config, raw := []byte("config"), []byte("catalogue")
	out, err := described(service, config, "codex", raw, decoder)
	if err != nil {
		t.Fatal(err)
	}
	if string(config) != "config" || string(raw) != "catalogue" {
		t.Fatal("decoder mutated caller bytes")
	}
	*configured.Harnesses["codex"].Models["alias"].DefaultEffort = "changed"
	*decoder.catalogue.Models[0].DefaultEffort = "changed"
	decoder.catalogue.Models[0].SupportedEfforts[0] = "changed"
	decoder.catalogue.Models[0].ID = "changed"
	decoder.order[0] = "changed"
	if *out.Configured[0].DefaultEffort != "high" || *out.Catalogue.Models[0].DefaultEffort != "low" || out.Catalogue.Models[0].SupportedEfforts[0] != "high" || out.Catalogue.Models[0].ID != "one" || out.Configured[0].Alias != "alias" {
		t.Fatalf("decoder aliases retained: %+v", out)
	}
	*out.Configured[0].DefaultEffort = "output"
	out.Catalogue.Models[0].SupportedEfforts[0] = "output"
	if *configured.Harnesses["codex"].Models["alias"].DefaultEffort != "changed" || decoder.catalogue.Models[0].SupportedEfforts[0] != "changed" {
		t.Fatal("output mutated decoder state")
	}
}
func TestCatalogueRejectsInvalidAdapterOrder(t *testing.T) {
	for _, order := range [][]string{nil, {}, {"other"}, {"alias", "alias"}} {
		configured, decoder := catalogueFixture()
		decoder.order = order
		if out, err := described(cataloguePolicyStub{configured}, nil, "codex", nil, decoder); out != nil || err == nil || err.Error() != CatalogueUnavailable {
			t.Fatalf("order %v: %v %v", order, out, err)
		}
	}
	configured, decoder := catalogueFixture()
	decoder.orderErr = errors.New("adapter")
	if _, err := described(cataloguePolicyStub{configured}, nil, "codex", nil, decoder); err == nil || err.Error() != CatalogueUnavailable {
		t.Fatalf("adapter error %v", err)
	}
	// Same cardinality still requires complete, unique membership.
	configured.Harnesses["codex"].Models["second"] = policy.Model{Model: "runtime"}
	decoder.orderErr = nil
	decoder.order = []string{"alias", "alias"}
	if _, err := described(cataloguePolicyStub{configured}, nil, "codex", nil, decoder); err == nil || err.Error() != CatalogueUnavailable {
		t.Fatal("duplicate accepted")
	}
}
func TestCatalogueMissingDependenciesAndInvalidValues(t *testing.T) {
	configured, decoder := catalogueFixture()
	for _, service := range []*Service{nil, New(Deps{Catalogue: decoder}), New(Deps{
		Policy:    policycap.New(policycap.Deps{}),
		Catalogue: decoder,
	})} {
		if _, err := service.Describe(context.Background(), DescribeQuery{Harness: "codex"}); err == nil || err.Error() != CatalogueUnavailable {
			t.Fatalf("nil service %v", err)
		}
	}
	service := cataloguePolicyStub{configured}
	if _, err := described(service, nil, "codex", nil, nil); err == nil || err.Error() != CatalogueUnavailable {
		t.Fatalf("nil decoder %v", err)
	}
	for _, harness := range []string{"", "Bad", "has space"} {
		if _, err := described(service, nil, harness, nil, decoder); err == nil || err.Error() != catalogueInvalid {
			t.Fatalf("harness %q: %v", harness, err)
		}
	}
	invalid := []codex.RuntimeCatalogue{{Status: "other"}, {Status: "unavailable"}, {
		Status: "ready",
		Source: "bad",
		Scope:  "x",
	}, {
		Status:     "ready",
		Source:     "model/list",
		Scope:      "x",
		ObservedAt: -1,
	}, {
		Status:     "ready",
		Source:     "model/list",
		Scope:      "x",
		ObservedAt: 9007199254740992,
	}}
	for _, observed := range invalid {
		decoder.catalogue = observed
		if _, err := described(service, nil, "codex", nil, decoder); err == nil || err.Error() != catalogueInvalid {
			t.Fatalf("catalogue %+v: %v", observed, err)
		}
	}
}

type mutatingCatalogueDecoder struct {
	*catalogueDecoderStub
	policy *policy.Policy
}

func (d mutatingCatalogueDecoder) ModelOrder(input clientport.ModelOrderParams) ([]string, error) {
	raw, harness := input.ConfigJSON, input.Harness

	d.policy.Harnesses[harness].Models["alias"] = policy.Model{Model: "mutated"}
	d.catalogue.Models[0].SupportedEfforts[0] = "mutated"
	return d.catalogueDecoderStub.ModelOrder(clientport.ModelOrderParams{
		ConfigJSON: raw,
		Harness:    harness,
	})
}
func TestCatalogueSnapshotsBeforeNextAdapterCall(t *testing.T) {
	configured, decoder := catalogueFixture()
	out, err := described(cataloguePolicyStub{configured}, nil, "codex", nil, mutatingCatalogueDecoder{decoder, configured})
	if err != nil {
		t.Fatal(err)
	}
	if out.Configured[0].Model != "runtime" || out.Configured[0].Available != "yes" || out.Configured[0].DefaultEffort == nil || *out.Configured[0].DefaultEffort != "high" || !*out.Configured[0].EffortAvailable || out.Catalogue.Models[0].SupportedEfforts[0] != "high" {
		t.Fatalf("snapshot changed: %+v", out)
	}
}
