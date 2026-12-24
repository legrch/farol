package install

import (
	"encoding/json"
	"strings"
	"testing"
)

// manifestJSON is a complete stable release manifest that both ParseManifest
// and ManifestValues admit; change edits the decoded fields first.
func manifestJSON(t *testing.T, change func(map[string]any)) []byte {
	t.Helper()
	value := map[string]any{
		"schema": "farol.github-release/1", "repository": "legrch/farol",
		"channel": "stable", "product": "Farol", "bundleId": "io.github.legrch.farol",
		"version": "0.5.20", "buildVersion": "76", "sourceCommit": strings.Repeat("a", 40),
		"sourceTreeDigest": strings.Repeat("b", 64), "buildId": strings.Repeat("c", 64),
		"artifactSha256": strings.Repeat("d", 64), "archiveSha256": strings.Repeat("e", 64),
		"archiveName": "Farol-0.5.20-darwin-arm64.zip", "archiveSize": 1024,
		"platform": "darwin", "arch": "arm64", "signing": "unsigned",
		"notarized": false, "sourceDirty": false,
	}
	if change != nil {
		change(value)
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// code is the code of an Error, or "" for nil.
func code(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
