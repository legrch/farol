package policy

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// compose is the describe action alone, taken from the production registry.
func compose(t *testing.T) map[string]envelope.Method {
	t.Helper()
	return map[string]envelope.Method{"task.models.describe": registry(t)["task.models.describe"]}
}

// catalogueConfigFixture is this test's own policy config, independent of the
// resolve test, so either read can move out of boot alone.
const catalogueConfigFixture = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`

const catalogueFixture = `{"status":"ready","source":"model/list","scope":"fixture-account","observedAt":1,"models":[{"id":"fixture","model":"fixture-model","displayName":"Fixture","hidden":true,"supportedEfforts":["high"]}]}`

func TestTaskModelCatalogueUsesTaskGoOwnerWithoutLifecycle(t *testing.T) {
	methods := compose(t)
	method := methods["task.models.describe"]
	if len(methods) != 1 || !method.Concurrent {
		t.Fatal("catalogue read must not activate Task lifecycle")
	}
	raw := []byte(`{"revision":"7","config":` + catalogueConfigFixture + `,"harness":"codex","catalogue":` + catalogueFixture + `}`)
	out, err := method.Handle(context.Background(), envelope.Request{Body: raw})
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("TaskModelCatalogueResponse", out.Data) != nil {
		t.Fatalf("Go catalogue unavailable: %#v %v", out, err)
	}
	var response wire.TaskModelCatalogueResponse
	if json.Unmarshal(out.Data, &response) != nil || response.Revision != "7" {
		t.Fatal("wrong revision")
	}
	var view struct {
		Harness     string  `json:"harness"`
		ConfigError *string `json:"configError"`
		Configured  []struct {
			Alias           string `json:"alias"`
			Available       string `json:"available"`
			EffortAvailable *bool  `json:"effortAvailable"`
		} `json:"configured"`
	}
	if json.Unmarshal(response.View, &view) != nil || view.Harness != "codex" || view.ConfigError != nil || len(view.Configured) != 1 || view.Configured[0].Alias != "small" || view.Configured[0].Available != "yes" || view.Configured[0].EffortAvailable == nil || !*view.Configured[0].EffortAvailable {
		t.Fatalf("wrong Task-owned availability: %s", response.View)
	}
}

func TestTaskModelCatalogueIngressAndCancellation(t *testing.T) {
	method := compose(t)["task.models.describe"]
	for _, raw := range []string{
		`{}`, `{"revision":"01","config":null,"harness":"codex","catalogue":{}}`,
		`{"revision":"1","config":null,"harness":"codex","catalogue":{},"grant":true}`,
		`{"revision":"1","revision":"2","config":null,"harness":"codex","catalogue":{}}`,
		`{"revision":"1","config":{"x":1,"x":2},"harness":"codex","catalogue":{}}`,
	} {
		out, err := method.Handle(context.Background(), envelope.Request{Body: []byte(raw)})
		if err != nil || out == nil || out.Status != "refused" {
			t.Fatalf("invalid ingress accepted: %s %#v %v", raw, out, err)
		}
	}
	raw := []byte(`{"revision":"1","config":null,"harness":"codex","catalogue":` + catalogueFixture + `}`)
	out, err := method.Handle(context.Background(), envelope.Request{
		OperationID: "effect",
		Body:        raw,
	})
	if err != nil || out == nil || out.Status != "refused" {
		t.Fatal("catalogue accepted effect identity")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err = method.Handle(ctx, envelope.Request{Body: raw})
	if err != nil || out == nil || out.Status != "unavailable" {
		t.Fatal("canceled read disclosed catalogue")
	}
}

type catalogueCase struct {
	name        string
	operationID string
	body        string
	cancelled   bool
	want        envelope.Outcome
}

const (
	catalogueRefused     = "invalid_ingress_request"
	catalogueUnavailable = "TASK_MODEL_CATALOGUE_UNAVAILABLE"
	catalogueConfigGone  = `"TASK_MODEL_CONFIG_UNAVAILABLE"`
	catalogueFixtureView = `{"status":"ready","source":"model/list","scope":"fixture-account","observedAt":1,"models":[{"id":"fixture","model":"fixture-model","displayName":"Fixture","hidden":true,"supportedEfforts":["high"]}]}`
	catalogueSmallYes    = `[{"alias":"small","model":"fixture-model","defaultEffort":"high","available":"yes","effortAvailable":true}]`
	catalogueSmallNo     = `[{"alias":"small","model":"fixture-model","defaultEffort":"high","available":"no","effortAvailable":false}]`
	catalogueSmallUnk    = `[{"alias":"small","model":"fixture-model","defaultEffort":"high","available":"unknown","effortAvailable":null}]`
)

// catalogueBody assembles a request from raw JSON members so edge values
// reach the handler exactly as written.
func catalogueBody(revision, config, harness, catalogue string) string {
	return `{"revision":` + revision + `,"config":` + config + `,"harness":` + harness + `,"catalogue":` + catalogue + `}`
}

// catalogueOK is the exact response for a request the owner answered.
func catalogueOK(revision, harness, catalogue, configError, configured string) envelope.Outcome {
	return envelope.Outcome{
		Status: "ok",
		Data:   json.RawMessage(`{"revision":"` + revision + `","view":{"harness":"` + harness + `","catalogue":` + catalogue + `,"configError":` + configError + `,"configured":` + configured + `}}`),
	}
}

func catalogueModels(count int, id func(int) string) string {
	var b strings.Builder
	b.WriteString(`{"status":"ready","source":"model/list","scope":"s","observedAt":1,"models":[`)
	for i := 0; i < count; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"id":"` + id(i) + `","model":"m` + strconv.Itoa(i) + `","displayName":"","hidden":false,"supportedEfforts":[]}`)
	}
	b.WriteString(`]}`)
	return b.String()
}

// escapedCatalogue is within every limit but that of its bytes: each character of
// a display name is written as an escape.
func escapedCatalogue() string {
	return strings.ReplaceAll(catalogueModels(2000, func(i int) string { return "i" + strconv.Itoa(i) }), `"displayName":""`, `"displayName":"`+strings.Repeat(`\u0061`, 120)+`"`)
}

// whitespaceTo grows a JSON object to an exact byte size with whitespace
// inside it, because whitespace outside a raw member is not retained.
func whitespaceTo(object string, size int) string {
	return object[:len(object)-1] + strings.Repeat(" ", size-len(object)) + "}"
}

func TestTaskModelCatalogueOutcomesAreExact(t *testing.T) {
	method := compose(t)["task.models.describe"]
	const rev = `"1"`
	const codex = `"codex"`
	refused := envelope.Outcome{
		Status: "refused",
		Code:   catalogueRefused,
	}
	unavailable := envelope.Outcome{
		Status: "unavailable",
		Code:   catalogueUnavailable,
	}
	unique := func(i int) string { return "i" + strconv.Itoa(i) }
	build := catalogueBody
	valid := build(rev, catalogueConfigFixture, codex, catalogueFixture)
	okFixture := func(revision string) envelope.Outcome {
		return catalogueOK(revision, "codex", catalogueFixtureView, `null`, catalogueSmallYes)
	}
	configGone := func(harness string) envelope.Outcome {
		return catalogueOK("1", harness, catalogueFixtureView, catalogueConfigGone, `[]`)
	}
	readyEmpty := func(observed string) string {
		return `{"status":"ready","source":"model/list","scope":"s","observedAt":` + observed + `,"models":[]}`
	}
	nested := func(depth int) string { return strings.Repeat("[", depth) + strings.Repeat("]", depth) }
	const unavailableCatalogue = `{"status":"unavailable","code":"c"}`
	const policyOne = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`
	cases := []catalogueCase{
		{name: "valid", body: valid, want: okFixture("1")},
		{name: "operation id present", operationID: "effect", body: valid, want: refused},
		{name: "empty body", body: ``, want: refused},
		{name: "empty object", body: `{}`, want: refused},
		{name: "array body", body: `[]`, want: refused},
		{name: "null body", body: `null`, want: refused},
		{name: "string body", body: `"x"`, want: refused},
		{name: "trailing json", body: valid + `{}`, want: refused},
		{name: "trailing garbage", body: valid + ` x`, want: refused},
		{name: "trailing whitespace", body: valid + "\n", want: okFixture("1")},
		{name: "truncated", body: valid[:len(valid)-1], want: refused},
		{name: "invalid utf8", body: build(rev, "\"\xff\"", codex, catalogueFixture), want: refused},
		{name: "unknown top-level field", body: valid[:len(valid)-1] + `,"grant":true}`, want: refused},
		{name: "duplicate revision", body: `{"revision":"1",` + valid[1:], want: refused},
		{name: "duplicate harness", body: valid[:len(valid)-1] + `,"harness":"codex"}`, want: refused},
		{name: "duplicate key nested in config", body: build(rev, `{"x":1,"x":2}`, codex, catalogueFixture), want: refused},
		{
			name: "duplicate key nested in catalogue",
			body: build(rev, catalogueConfigFixture, codex, `{"status":"unavailable","code":"c","code":"d"}`),
			want: refused,
		},
		{
			name: "duplicate key in catalogue model",
			body: build(rev, catalogueConfigFixture, codex, `{"status":"ready","source":"model/list","scope":"s","observedAt":1,"models":[{"id":"a","id":"b","model":"m","displayName":"","hidden":false,"supportedEfforts":[]}]}`),
			want: refused,
		},
		{
			name: "missing revision",
			body: `{"config":` + catalogueConfigFixture + `,"harness":"codex","catalogue":` + catalogueFixture + `}`,
			want: refused,
		},
		{
			name: "missing config",
			body: `{"revision":"1","harness":"codex","catalogue":` + catalogueFixture + `}`,
			want: refused,
		},
		{
			name: "missing harness",
			body: `{"revision":"1","config":` + catalogueConfigFixture + `,"catalogue":` + catalogueFixture + `}`,
			want: refused,
		},
		{
			name: "missing catalogue",
			body: `{"revision":"1","config":` + catalogueConfigFixture + `,"harness":"codex"}`,
			want: refused,
		},
		{name: "revision number", body: build(`1`, catalogueConfigFixture, codex, catalogueFixture), want: refused},
		{name: "revision null", body: build(`null`, catalogueConfigFixture, codex, catalogueFixture), want: refused},
		{name: "revision object", body: build(`{}`, catalogueConfigFixture, codex, catalogueFixture), want: refused},
		{name: "revision empty", body: build(`""`, catalogueConfigFixture, codex, catalogueFixture), want: refused},
		{name: "revision zero", body: build(`"0"`, catalogueConfigFixture, codex, catalogueFixture), want: okFixture("0")},
		{name: "revision leading zero", body: build(`"01"`, catalogueConfigFixture, codex, catalogueFixture), want: refused},
		{
			name: "revision max uint64",
			body: build(`"18446744073709551615"`, catalogueConfigFixture, codex, catalogueFixture),
			want: okFixture("18446744073709551615"),
		},
		{
			name: "revision above uint64",
			body: build(`"18446744073709551616"`, catalogueConfigFixture, codex, catalogueFixture),
			want: refused,
		},
		{
			name: "revision 21 digits",
			body: build(`"100000000000000000000"`, catalogueConfigFixture, codex, catalogueFixture),
			want: refused,
		},
		{
			name: "revision very long",
			body: build(`"`+strings.Repeat("1", 4096)+`"`, catalogueConfigFixture, codex, catalogueFixture),
			want: refused,
		},
		{name: "revision non-digit", body: build(`"1a"`, catalogueConfigFixture, codex, catalogueFixture), want: refused},
		{name: "revision negative", body: build(`"-1"`, catalogueConfigFixture, codex, catalogueFixture), want: refused},
		{name: "revision padded", body: build(`" 1"`, catalogueConfigFixture, codex, catalogueFixture), want: refused},
		{
			name: "revision unicode digit",
			body: build(`"\u0661"`, catalogueConfigFixture, codex, catalogueFixture),
			want: refused,
		},
		{name: "harness number", body: build(rev, catalogueConfigFixture, `1`, catalogueFixture), want: refused},
		{name: "harness null", body: build(rev, catalogueConfigFixture, `null`, catalogueFixture), want: refused},
		{name: "harness empty", body: build(rev, catalogueConfigFixture, `""`, catalogueFixture), want: refused},
		{name: "harness uppercase", body: build(rev, catalogueConfigFixture, `"Codex"`, catalogueFixture), want: refused},
		{
			name: "harness unknown",
			body: build(rev, catalogueConfigFixture, `"claude"`, catalogueFixture),
			want: configGone("claude"),
		},
		{
			name: "harness 80 bytes",
			body: build(rev, catalogueConfigFixture, `"`+strings.Repeat("a", 80)+`"`, catalogueFixture),
			want: configGone(strings.Repeat("a", 80)),
		},
		{
			name: "harness 81 bytes",
			body: build(rev, catalogueConfigFixture, `"`+strings.Repeat("a", 81)+`"`, catalogueFixture),
			want: refused,
		},
		{name: "config null", body: build(rev, `null`, codex, catalogueFixture), want: configGone("codex")},
		{name: "config empty object", body: build(rev, `{}`, codex, catalogueFixture), want: configGone("codex")},
		{name: "config string", body: build(rev, `"x"`, codex, catalogueFixture), want: configGone("codex")},
		{name: "config array", body: build(rev, `[]`, codex, catalogueFixture), want: configGone("codex")},
		{
			name: "config fails policy schema",
			body: build(rev, `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"missing","models":{"small":{"model":"fixture-model"}}}}}`, codex, catalogueFixture),
			want: configGone("codex"),
		},
		{
			name: "config unknown policy field",
			body: build(rev, `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model"}}}},"extra":1}`, codex, catalogueFixture),
			want: configGone("codex"),
		},
		{name: "config nested 30 deep", body: build(rev, nested(30), codex, catalogueFixture), want: configGone("codex")},
		{name: "config nested 40 deep", body: build(rev, nested(40), codex, catalogueFixture), want: refused},
		{
			name: "config exactly 1 MiB",
			body: build(rev, whitespaceTo(policyOne, 1<<20), codex, catalogueFixture),
			want: okFixture("1"),
		},
		// The kit carries raw JSON compacted, so the limits count no padding.
		{
			name: "config padded past 1 MiB",
			body: build(rev, whitespaceTo(policyOne, 1<<20+1), codex, catalogueFixture),
			want: okFixture("1"),
		},
		{name: "catalogue null", body: build(rev, catalogueConfigFixture, codex, `null`), want: unavailable},
		{name: "catalogue empty object", body: build(rev, catalogueConfigFixture, codex, `{}`), want: unavailable},
		{name: "catalogue string", body: build(rev, catalogueConfigFixture, codex, `"x"`), want: unavailable},
		{name: "catalogue array", body: build(rev, catalogueConfigFixture, codex, `[]`), want: unavailable},
		{
			name: "catalogue status loading",
			body: build(rev, catalogueConfigFixture, codex, `{"status":"loading"}`),
			want: unavailable,
		},
		{
			name: "catalogue status unavailable",
			body: build(rev, catalogueConfigFixture, codex, `{"status":"unavailable","code":"offline"}`),
			want: catalogueOK("1", "codex", `{"status":"unavailable","code":"offline"}`, `null`, catalogueSmallUnk),
		},
		{
			name: "catalogue unavailable without code",
			body: build(rev, catalogueConfigFixture, codex, `{"status":"unavailable"}`),
			want: unavailable,
		},
		{
			name: "catalogue ready empty models",
			body: build(rev, catalogueConfigFixture, codex, readyEmpty(`1`)),
			want: catalogueOK("1", "codex", readyEmpty(`1`), `null`, catalogueSmallNo),
		},
		{
			name: "catalogue ready null models",
			body: build(rev, catalogueConfigFixture, codex, `{"status":"ready","source":"model/list","scope":"s","observedAt":1,"models":null}`),
			want: unavailable,
		},
		{
			name: "catalogue ready wrong source",
			body: build(rev, catalogueConfigFixture, codex, `{"status":"ready","source":"other","scope":"s","observedAt":1,"models":[]}`),
			want: unavailable,
		},
		{
			name: "catalogue ready negative observedAt",
			body: build(rev, catalogueConfigFixture, codex, readyEmpty(`-1`)),
			want: unavailable,
		},
		{
			name: "catalogue ready fractional observedAt",
			body: build(rev, catalogueConfigFixture, codex, readyEmpty(`1.5`)),
			want: unavailable,
		},
		{
			name: "catalogue ready max safe observedAt",
			body: build(rev, catalogueConfigFixture, codex, readyEmpty(`9007199254740991`)),
			want: catalogueOK("1", "codex", readyEmpty(`9007199254740991`), `null`, catalogueSmallNo),
		},
		{
			name: "catalogue ready unsafe observedAt",
			body: build(rev, catalogueConfigFixture, codex, readyEmpty(`9007199254740992`)),
			want: refused,
		},
		{
			name: "catalogue 2000 models",
			body: build(rev, catalogueConfigFixture, codex, catalogueModels(2000, unique)),
			want: catalogueOK("1", "codex", catalogueModels(2000, unique), `null`, catalogueSmallNo),
		},
		{
			name: "catalogue 2001 models",
			body: build(rev, catalogueConfigFixture, codex, catalogueModels(2001, unique)),
			want: unavailable,
		},
		{
			name: "catalogue duplicate model ids",
			body: build(rev, catalogueConfigFixture, codex, catalogueModels(2, func(int) string { return "same" })),
			want: catalogueOK("1", "codex", catalogueModels(2, func(int) string { return "same" }), `null`, catalogueSmallNo),
		},
		{
			name: "catalogue duplicate model names first wins",
			body: build(rev, catalogueConfigFixture, codex, `{"status":"ready","source":"model/list","scope":"s","observedAt":1,"models":[{"id":"a","model":"fixture-model","displayName":"","hidden":true,"supportedEfforts":[]},{"id":"b","model":"fixture-model","displayName":"","hidden":false,"supportedEfforts":["high"]}]}`),
			want: catalogueOK("1", "codex", `{"status":"ready","source":"model/list","scope":"s","observedAt":1,"models":[{"id":"a","model":"fixture-model","displayName":"","hidden":true,"supportedEfforts":[]},{"id":"b","model":"fixture-model","displayName":"","hidden":false,"supportedEfforts":["high"]}]}`, `null`, `[{"alias":"small","model":"fixture-model","defaultEffort":"high","available":"yes","effortAvailable":false}]`),
		},
		{
			name: "catalogue exactly 1 MiB",
			body: build(rev, catalogueConfigFixture, codex, whitespaceTo(unavailableCatalogue, 1<<20)),
			want: catalogueOK("1", "codex", unavailableCatalogue, `null`, catalogueSmallUnk),
		},
		{
			name: "catalogue padded past 1 MiB",
			body: build(rev, catalogueConfigFixture, codex, whitespaceTo(unavailableCatalogue, 1<<20+1)),
			want: catalogueOK("1", "codex", unavailableCatalogue, `null`, catalogueSmallUnk),
		},
		{
			name: "catalogue over 1 MiB of content",
			body: build(rev, catalogueConfigFixture, codex, escapedCatalogue()),
			want: unavailable,
		},
		{name: "cancelled context on valid request", body: valid, cancelled: true, want: unavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancelled {
				cancel()
			}
			out, err := method.Handle(ctx, envelope.Request{
				OperationID: tc.operationID,
				Body:        []byte(tc.body),
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if out == nil || !reflect.DeepEqual(*out, tc.want) {
				t.Fatalf("outcome %#v, want %#v", out, tc.want)
			}
		})
	}
}

func TestTaskModelCatalogueMethodSetIsClosedAndConcurrent(t *testing.T) {
	methods := compose(t)
	if len(methods) != 1 {
		t.Fatalf("method set %d, want exactly task.models.describe", len(methods))
	}
	method, ok := methods["task.models.describe"]
	if !ok || !method.Concurrent || method.Handle == nil || method.AfterReply != nil {
		t.Fatalf("task.models.describe %#v", method)
	}
}
