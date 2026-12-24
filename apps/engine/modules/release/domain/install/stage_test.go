package install

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildMatches(t *testing.T) {
	values := map[string]string{
		"version": "0.5.20", "buildVersion": "76", "buildId": strings.Repeat("a", 64),
		"sourceCommit": strings.Repeat("b", 40), "sourceTreeDigest": strings.Repeat("c", 64),
	}
	base := func() map[string]any {
		return map[string]any{
			"version": values["version"], "buildVersion": values["buildVersion"],
			"buildId": values["buildId"], "sourceCommit": values["sourceCommit"],
			"sourceTreeDigest": values["sourceTreeDigest"], "updateChannel": "github-stable",
			"sourceDirty": false,
		}
	}
	encode := func(v map[string]any) []byte {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if !BuildMatches(encode(base()), values) {
		t.Fatal("matching staged build refused")
	}
	for _, key := range []string{"version", "buildVersion", "buildId", "sourceCommit", "sourceTreeDigest", "updateChannel", "sourceDirty"} {
		build := base()
		build[key] = "changed"
		if key == "sourceDirty" {
			build[key] = true
		}
		if BuildMatches(encode(build), values) {
			t.Fatalf("changed %s admitted", key)
		}
	}
	if BuildMatches([]byte("{"), values) || BuildMatches(nil, values) {
		t.Fatal("unreadable build identity admitted")
	}
}
