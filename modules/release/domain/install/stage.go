package install

import "encoding/json"

// BuildMatches binds the staged bundle's build identity to the verified
// manifest values: the same version, build and source, from a clean
// github-stable build.
func BuildMatches(data []byte, values map[string]string) bool {
	var build struct {
		Version          string `json:"version"`
		BuildVersion     string `json:"buildVersion"`
		BuildID          string `json:"buildId"`
		SourceCommit     string `json:"sourceCommit"`
		SourceTreeDigest string `json:"sourceTreeDigest"`
		UpdateChannel    string `json:"updateChannel"`
		SourceDirty      bool   `json:"sourceDirty"`
	}
	return json.Unmarshal(data, &build) == nil && build.Version == values["version"] && build.BuildVersion == values["buildVersion"] && build.BuildID == values["buildId"] && build.SourceCommit == values["sourceCommit"] && build.SourceTreeDigest == values["sourceTreeDigest"] && build.UpdateChannel == "github-stable" && !build.SourceDirty
}
