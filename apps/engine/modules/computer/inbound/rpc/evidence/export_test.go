package evidence

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestTheCommandCarriesTheDesktopsFacts(t *testing.T) {
	p := &publisher{}
	status, code, data := call(t, served(t, p, once()), "operation-1", body(nil))
	if status != "ok" || code != "" || data != `{"fileName":"support.json","bytes":7,"sha256":"`+strings.Repeat("c", 64)+`"}` {
		t.Fatal(status, code, data)
	}
	got := p.seen[0]
	if got.Target != "/chosen/support.json" || got.Writer != writer || got.Facts.Build.Schema != 1 || !got.Facts.Build.SourceDirty ||
		got.Facts.Build.BuildVersion != nil || got.Facts.Runtime.State != "ready" || got.Facts.Runtime.Identity != nil ||
		!got.Facts.Capabilities.LiveProvider || got.Facts.Capabilities.NativeAgent || got.Facts.Embedded.Chrome != nil ||
		*got.Facts.Embedded.Electron != "44.4.1" || got.Facts.Tasks.Total != 4 || got.Facts.Tasks.Running != 3 ||
		got.Facts.Tasks.Waiting != 2 || got.Facts.Tasks.Failed != 1 {
		t.Fatalf("%+v", got)
	}
	counters := audit.Counters{
		UnmappedCodes:              1,
		WriteFailures:              2,
		DroppedEntries:             3,
		UnrecordedUncertainEntries: 4,
		RejectedMetadata:           5,
		RecentRejections: []audit.Rejection{{
			Kind: "general.update",
			Issues: []audit.Issue{{
				Path: "target",
				Code: "custom",
			}},
		}},
	}
	if !reflect.DeepEqual(got.Counters, counters) || len(got.Active) != 1 {
		t.Fatalf("%+v %v", got.Counters, got.Active)
	}
}

func TestARefusedCommandPublishesNothing(t *testing.T) {
	p := &publisher{}
	methods := served(t, p, once())
	for name, raw := range map[string][]byte{
		"extra field":  body(func(in map[string]any) { in["diagnostics"] = "x" }),
		"extra build":  body(func(in map[string]any) { in["build"].(map[string]any)["token"] = "x" }),
		"no target":    body(func(in map[string]any) { delete(in, "target") }),
		"long node":    body(func(in map[string]any) { in["node"] = strings.Repeat("1", 200) }),
		"bad writer":   body(func(in map[string]any) { in["writer"] = "another" }),
		"six rejected": body(func(in map[string]any) { in["recentRejections"] = make([]any, 6) }),
	} {
		if status, code, _ := call(t, methods, "operation-"+name[:4], raw); status != "refused" || code != "invalid_ingress_request" {
			t.Fatal(name, status, code)
		}
	}
	if status, code, _ := call(t, methods, "", body(nil)); status != "refused" || code != "invalid_ingress_request" || len(p.seen) != 0 {
		t.Fatal("without an operation", status, code)
	}
}

// The command without a pipe takes the same request and nothing else.
func TestExportPublishesOnlyARequest(t *testing.T) {
	p := &publisher{}
	export := Export(p)
	if receipt, request, err := export(context.Background(), []byte("{")); request || err != nil || receipt != (wire.SupportExportResponse{}) || len(p.seen) != 0 {
		t.Fatal("no request", receipt, request, err)
	}
	receipt, request, err := export(context.Background(), body(nil))
	if !request || err != nil || receipt != (wire.SupportExportResponse{
		FileName: "support.json",
		Bytes:    7,
		Sha256:   strings.Repeat("c", 64),
	}) || len(p.seen) != 1 || p.seen[0].Target != "/chosen/support.json" {
		t.Fatal("receipt", receipt, request, err)
	}
	refused := errors.New("refused")
	p.err = refused
	if receipt, request, err := export(context.Background(), body(nil)); !request || err != refused || receipt != (wire.SupportExportResponse{}) {
		t.Fatal("refusal", receipt, request, err)
	}
}
