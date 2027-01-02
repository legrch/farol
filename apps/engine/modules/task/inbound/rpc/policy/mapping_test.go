package policy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	policysvc "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

const catalogueConfig = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"z","models":{"z":{"model":"present","defaultEffort":"high"},"a":{"model":"missing"},"b":{"model":"present"}}}}}`
const catalogueReady = `{"status":"ready","source":"model/list","scope":"fixture","observedAt":0,"models":[{"id":"one","model":"present","displayName":"First","hidden":true,"supportedEfforts":[]},{"id":"two","model":"present","displayName":"Second","hidden":false,"supportedEfforts":["high"]}]}`

func described(owner Owner, config, catalogue, harness string) (*view, error) {
	answer, err := New(owner).Describe(context.Background(), &taskv1.ModelCatalogueRequest{
		Config:    []byte(config),
		Catalogue: []byte(catalogue),
		Harness:   harness,
	})
	if err != nil {
		return nil, err
	}
	result, err := owner.DescribePolicy(context.Background(), policysvc.DescribePolicyQuery{
		Config:    []byte(config),
		Catalogue: []byte(catalogue),
		Harness:   harness,
	})
	if err != nil {
		return nil, err
	}
	out := viewed(result)
	// The answer carries the view as it spells itself.
	if raw, err := json.Marshal(out); err != nil || string(raw) != string(answer.GetView()) {
		return nil, fmt.Errorf("the answer carries another view: %s %v", answer.GetView(), err)
	}
	return &out, nil
}

func newOwner() Owner {
	return composeService()
}

func describe(t *testing.T, config, catalogue string) *view {
	t.Helper()
	out, err := described(newOwner(), config, catalogue, "codex")
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func TestCatalogueProjectionAndWire(t *testing.T) {
	out := describe(t, catalogueConfig, catalogueReady)
	if out.ConfigError != nil || len(out.Configured) != 3 {
		t.Fatalf("unexpected view %+v", out)
	}
	for i, want := range []struct {
		alias     string
		available string
		effort    bool
	}{{"z", "yes", false}, {"a", "no", false}, {"b", "yes", true}} {
		row := out.Configured[i]
		if row.Alias != want.alias || row.Available != want.available || row.EffortAvailable == nil || *row.EffortAvailable != want.effort {
			t.Fatalf("row %+v", row)
		}
	}
	if !out.Catalogue.Models[0].Hidden || out.Catalogue.Models[1].ID != "two" {
		t.Fatal("observations changed")
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"harness":"codex","catalogue":` + catalogueReady + `,"configError":null,"configured":[{"alias":"z","model":"present","defaultEffort":"high","available":"yes","effortAvailable":false},{"alias":"a","model":"missing","available":"no","effortAvailable":false},{"alias":"b","model":"present","available":"yes","effortAvailable":true}]}`
	if string(raw) != want {
		t.Fatalf("wire:\n%s\nwant:\n%s", raw, want)
	}
	unavailable := describe(t, catalogueConfig, `{"status":"unavailable","code":"FIXTURE_OFFLINE"}`)
	for _, row := range unavailable.Configured {
		if row.Available != "unknown" || row.EffortAvailable != nil {
			t.Fatalf("unavailable row %+v", row)
		}
	}
	raw, _ = json.Marshal(unavailable)
	if !strings.Contains(string(raw), `"catalogue":{"status":"unavailable","code":"FIXTURE_OFFLINE"}`) {
		t.Fatalf("unavailable wire %s", raw)
	}
}
func TestCatalogueConfigurationValidationAndOrder(t *testing.T) {
	invalid := []string{"", `null`, `{}`, strings.Replace(catalogueConfig, `"model":"present"`, `"model":"invalid space"`, 1), strings.Replace(catalogueConfig, `"harnesses":{`, `"harnesses":{"other":{"defaultModel":"x","models":{"x":{"model":"invalid space"}}},`, 1)}
	for _, config := range invalid {
		out := describe(t, config, catalogueReady)
		if out.ConfigError == nil || *out.ConfigError != "TASK_MODEL_CONFIG_UNAVAILABLE" || len(out.Configured) != 0 || out.Catalogue.Models[0].ID != "one" {
			t.Fatalf("invalid config view %+v", out)
		}
		raw, _ := json.Marshal(out)
		if !strings.Contains(string(raw), `"configured":[]`) {
			t.Fatalf("nil array: %s", raw)
		}
	}
	other := strings.ReplaceAll(catalogueConfig, "codex", "other")
	out := describe(t, other, catalogueReady)
	if out.ConfigError == nil {
		t.Fatal("missing harness accepted")
	}
	aliases := make([]string, 64)
	for i := range aliases {
		aliases[i] = fmt.Sprintf(`"alias-%02d":{"model":"present"}`, 63-i)
	}
	config := `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"alias-63","models":{` + strings.Join(aliases, ",") + `}}}}`
	out = describe(t, config, catalogueReady)
	if len(out.Configured) != 64 {
		t.Fatal("wrong count")
	}
	for i, row := range out.Configured {
		if row.Alias != fmt.Sprintf("alias-%02d", 63-i) {
			t.Fatalf("source ordering lost: %v", out.Configured)
		}
	}
}
func TestCatalogueEmptyAndEffortCases(t *testing.T) {
	empty := `{"status":"ready","source":"model/list","scope":"fixture","observedAt":0,"models":[]}`
	out := describe(t, catalogueConfig, empty)
	for _, row := range out.Configured {
		if row.Available != "no" || row.EffortAvailable == nil || *row.EffortAvailable {
			t.Fatalf("empty row %+v", row)
		}
	}
	config := strings.Replace(catalogueConfig, `"defaultEffort":"high"`, `"defaultEffort":"low"`, 1)
	runtime := strings.Replace(catalogueReady, `"supportedEfforts":[]`, `"supportedEfforts":["low"],"defaultEffort":"high"`, 1)
	out = describe(t, config, runtime)
	if !*out.Configured[0].EffortAvailable {
		t.Fatal("supported configured effort rejected")
	}
	raw, _ := json.Marshal(describe(t, "null", empty))
	if !strings.Contains(string(raw), `"models":[]`) {
		t.Fatalf("empty models %s", raw)
	}
}

type cancellingCatalogue struct {
	policyclient.JSONDecoder
	cancel context.CancelFunc
}

func (d cancellingCatalogue) DecodeCatalogue(raw []byte) (codex.RuntimeCatalogue, error) {
	out, err := d.JSONDecoder.DecodeCatalogue(raw)
	d.cancel()
	return out, err
}
func TestCatalogueCancellationAndFailures(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := &taskv1.ModelCatalogueRequest{
		Config:    []byte(catalogueConfig),
		Catalogue: []byte(catalogueReady),
		Harness:   "codex",
	}
	ctxAfter, cancelAfter := context.WithCancel(context.Background())
	after := policysvc.New(policysvc.Deps{
		Policy: policycap.New(policycap.Deps{
			Decoder:   policyclient.JSONDecoder{},
			Digester:  nil,
			Supported: nil,
		}),
		Catalogue: cancellingCatalogue{cancel: cancelAfter},
	})
	missing := policysvc.New(policysvc.Deps{})
	missing = nil
	for i, tt := range []struct {
		owner Owner
		ctx   context.Context
	}{{newOwner(), ctx}, {after, ctxAfter}, {policysvc.New(policysvc.Deps{Catalogue: policyclient.JSONDecoder{}}), context.Background()}, {policysvc.New(policysvc.Deps{
		Policy: policycap.New(policycap.Deps{
			Decoder:   policyclient.JSONDecoder{},
			Digester:  nil,
			Supported: nil,
		}),
		Catalogue: nil,
	}), context.Background()}, {missing, context.Background()}} {
		if out, err := New(tt.owner).Describe(tt.ctx, request); out != nil || err == nil {
			t.Fatalf("%d: unexpected %v %v", i, out, err)
		}
	}
	for _, bad := range [][2]string{{"Bad", catalogueReady}, {"codex", `null`}} {
		var failure *policysvc.CatalogueFailure
		if out, err := described(newOwner(), catalogueConfig, bad[1], bad[0]); out != nil || !errors.As(err, &failure) || failure.Code != "TASK_MODEL_CATALOGUE_INVALID" {
			t.Fatalf("unexpected invalid %v %v", out, err)
		}
	}
}

func TestACatalogueOfNoStateIsNotSpelled(t *testing.T) {
	if raw, err := json.Marshal(viewed(&policysvc.DescribePolicyResult{})); err == nil || !errors.Is(err, errStatus) {
		t.Fatalf("%s %v", raw, err)
	}
}

func TestCatalogueDoesNotChangeResolution(t *testing.T) {
	service := newOwner()
	query := policysvc.ResolvePolicyQuery{
		Config:    []byte(catalogueConfig),
		Selection: []byte(`{}`),
	}
	before, err := service.ResolvePolicy(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.DescribePolicy(context.Background(), policysvc.DescribePolicyQuery{
		Config:    []byte(catalogueConfig),
		Harness:   "codex",
		Catalogue: []byte(catalogueReady),
	}); err != nil {
		t.Fatal(err)
	}
	after, err := service.ResolvePolicy(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if string(a) != string(b) || after.Status != policy.Ready {
		t.Fatalf("resolution changed %s %s", a, b)
	}
}
