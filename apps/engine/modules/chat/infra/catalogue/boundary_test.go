package catalogue_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/infra/catalogue"
)

func TestMalformedUnknownFieldsAndEffortDeclarations(t *testing.T) {
	for _, unknown := range []string{`{"x":0,"x":1}`, `[` + strings.Repeat(`0,`, catalogue.MaxRows) + `0]`, `"` + strings.Repeat("x", 4097) + `"`, `{"x":` + strings.Repeat("[", 18) + `0` + strings.Repeat("]", 18) + `}`} {
		for _, source := range []string{planJSON, appJSON} {
			raw := []byte(source[:len(source)-1] + `,"unknown":` + unknown + `}`)
			if _, err := catalogue.ParseSIWC(raw); err == nil {
				t.Fatal("accepted malformed SIWC unknown field")
			}
			if _, err := catalogue.ParseAppServer(raw); err == nil {
				t.Fatal("accepted malformed App Server unknown field")
			}
		}
	}
	for _, raw := range []string{
		strings.Replace(planJSON, `[{"effort":"deliberate"}]`, `[{"effort":"deliberate"},{"effort":"deliberate"}]`, 1),
		strings.Replace(planJSON, `[{"effort":"deliberate"}]`, `[]`, 1),
		strings.Replace(planJSON, `"supported_reasoning_levels":[{"effort":"deliberate"}],`, ``, 1),
	} {
		if _, err := catalogue.ParseSIWC([]byte(raw)); err != catalogue.Invalid {
			t.Fatal("accepted inconsistent SIWC effort/default")
		}
	}
	for _, raw := range []string{
		strings.Replace(appJSON, `[{"reasoningEffort":"deliberate","description":"Fixture effort"}]`, `[{"reasoningEffort":"deliberate"},{"reasoningEffort":"deliberate"}]`, 1),
		strings.Replace(appJSON, `,"defaultReasoningEffort":"deliberate"`, ``, 1),
	} {
		if _, err := catalogue.ParseAppServer([]byte(raw)); err != catalogue.Invalid {
			t.Fatal("accepted inconsistent App Server effort/default")
		}
	}
	for _, parse := range []func([]byte) (catalogue.Rows, error){catalogue.ParseSIWC, catalogue.ParseAppServer} {
		if _, err := parse([]byte{'{', '"', 0xff, '"', ':', '0', '}'}); err != catalogue.Invalid {
			t.Fatal("accepted invalid UTF8")
		}
	}
}

func TestParsedLabelsRemainValidDomainValues(t *testing.T) {
	for _, label := range []string{" padded", "padded ", "control\u0085label"} {
		encoded, _ := json.Marshal(label)
		for _, v := range []struct {
			raw, key string
			parse    func([]byte) (catalogue.Rows, error)
		}{
			{planJSON, `"display_name":"Fixture Model"`, catalogue.ParseSIWC},
			{appJSON, `"displayName":"Fixture Model"`, catalogue.ParseAppServer},
		} {
			key := strings.SplitN(v.key, ":", 2)[0]
			if _, err := v.parse([]byte(strings.Replace(v.raw, v.key, key+":"+string(encoded), 1))); err != catalogue.Invalid {
				t.Fatalf("accepted unusable label %q: %v", label, err)
			}
		}
	}
}
