package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
)

func TestAProbeNamesItsHostAndWhatThePickCameFrom(t *testing.T) {
	at := service.Host{Root: "/root", Home: "/home", Temp: "/temp"}
	for body, want := range map[string]*client.TunnelExecutable{
		"": nil, `,"expectedPath":"/client","expectedSha256":"digest"`: {Path: "/client", SHA256: "digest"},
		`,"expectedPath":"/client"`: {Path: "/client"}, `,"expectedSha256":"digest"`: {SHA256: "digest"},
	} {
		owner := &recorder{probed: service.ProbeResult{Job: 18446744073709551615}}
		answers(t, call(t, owner, probe, `{`+host+`,"executablePath":"/picked"`+body+`}`), `{"job":"18446744073709551615"}`)
		got := owner.calls[0].(service.ProbeCommand)
		if got.Host != at || got.Selection.Path != "/picked" || (got.Selection.Expected == nil) != (want == nil) || want != nil && *got.Selection.Expected != *want {
			t.Fatal(body, got)
		}
	}
	refused := &recorder{probed: service.ProbeResult{Refused: "CONNECTOR_STOP_REQUIRED"}}
	if out := call(t, refused, probe, bodies[probe]); out.Status != "refused" || out.Code != "CONNECTOR_STOP_REQUIRED" || out.Data != nil {
		t.Fatal(out)
	}
}
