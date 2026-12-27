package selection

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
)

// Fixed IDs were generated independently with createBuildIdentity in Node 24.
func TestReadInstalledIdentity(t *testing.T) {
	artifact := strings.Repeat("c", 64)
	const id = "93e4d4c26c5e0c0604d3d0bd01e6c86baf29e32aa539db61fefddefcc03604cf"
	const raw = `{"schema":1,"product":"Farol","version":"1.2.3","bundleId":"io.github.legrch.farol","updateChannel":"github-stable","buildVersion":"123","builtAt":"2026-12-27T00:01:02.003Z","sourceCommit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sourceTreeDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","sourceDirty":false,"buildId":"93e4d4c26c5e0c0604d3d0bd01e6c86baf29e32aa539db61fefddefcc03604cf"}`
	read := func() map[string]any {
		v, ok := document.Decode([]byte(raw))
		if !ok {
			t.Fatal("fixture")
		}
		return v.(map[string]any)
	}
	expected := Running{Installed: Installed{Version: "1.2.3", BuildVersion: "123"}, Channel: Stable, BuildID: id, SourceCommit: strings.Repeat("a", 40), SourceTreeDigest: strings.Repeat("b", 64), Artifact: artifact}
	if got, ok := ReadIdentity(read(), artifact); !ok || got != expected {
		t.Fatal("installed", got, ok)
	}
	for name, patch := range map[string]map[string]any{
		"dirty with own id":   {"sourceDirty": true, "buildId": "b97551a4e9a63edef7411cd0dc9db873be7b46c0efed36062fc6e54cafc0ddf2"},
		"preview with own id": {"updateChannel": "local-preview-only", "buildId": "7f03c1666faf3114ec6889b22e4c88a15d71b274d700290a9b9ebf25ff2356ee"},
		"forged provenance":   {"sourceCommit": strings.Repeat("d", 40)},
		"other tree":          {"sourceTreeDigest": artifact},
		"other build":         {"buildVersion": "124"},
		"not clean":           {"sourceDirty": nil},
		"missing precision":   {"builtAt": "2026-12-27T00:01:02Z"},
		"wrong channel":       {"updateChannel": "github-owner-beta"},
		"extra":               {"other": true},
		"renamed":             {"product": "Owner Preview"},
		"wrong type":          {"buildVersion": 123},
	} {
		v := read()
		for key, value := range patch {
			v[key] = value
		}
		if got, ok := ReadIdentity(v, artifact); ok || got != (Running{}) {
			t.Errorf("%s returned %+v", name, got)
		}
	}
	if _, ok := ReadIdentity(read(), ""); ok {
		t.Fatal("unmeasured")
	}
}
