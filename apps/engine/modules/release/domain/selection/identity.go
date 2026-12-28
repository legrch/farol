package selection

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

// The field order is the build ID preimage in tooling/build-identity-contract.mjs.
// Every admitted string is ASCII and needs no JSON escaping.
type identityPayload struct {
	Schema           int64  `json:"schema"`
	Product          string `json:"product"`
	Version          string `json:"version"`
	BundleID         string `json:"bundleId"`
	UpdateChannel    string `json:"updateChannel"`
	BuildVersion     string `json:"buildVersion"`
	BuiltAt          string `json:"builtAt"`
	SourceCommit     string `json:"sourceCommit"`
	SourceTreeDigest string `json:"sourceTreeDigest"`
	SourceDirty      bool   `json:"sourceDirty"`
}

// ReadIdentity projects a clean installed release from its duplicate-free
// build document. The caller separately verifies the plist, the approved
// build and the complete tree. Preview has no installed release feed.
func ReadIdentity(object map[string]any, artifact string) (Running, bool) {
	if !document.Exactly(object, []string{"schema", "product", "version", "bundleId", "updateChannel", "buildVersion", "builtAt", "sourceCommit", "sourceTreeDigest", "sourceDirty", "buildId"}) ||
		object["sourceDirty"] != false || !digest.Valid(artifact) {
		return Running{}, false
	}
	text := func(key string) string { s, _ := object[key].(string); return s }
	schema, ok := document.Whole(object["schema"])
	payload := identityPayload{
		Schema: schema, Product: text("product"), Version: text("version"), BundleID: text("bundleId"),
		UpdateChannel: text("updateChannel"), BuildVersion: text("buildVersion"), BuiltAt: text("builtAt"),
		SourceCommit: text("sourceCommit"), SourceTreeDigest: text("sourceTreeDigest"),
	}
	var channel Channel
	switch payload.UpdateChannel {
	case "github-stable":
		channel = Stable
	case "github-owner-beta":
		channel = OwnerBeta
	default:
		return Running{}, false
	}
	const layout = "2006-01-02T15:04:05.000Z"
	at, err := time.ParseInLocation(layout, payload.BuiltAt, time.UTC)
	if !ok || schema != 1 || payload.Product != "Farol" || payload.BundleID != "io.github.legrch.farol" ||
		!channel.Holds(payload.Version) || len(payload.BuildVersion) > 9 || !buildForm.MatchString(payload.BuildVersion) ||
		!commitForm.MatchString(payload.SourceCommit) || !digest.Valid(payload.SourceTreeDigest) ||
		err != nil || at.Format(layout) != payload.BuiltAt {
		return Running{}, false
	}
	raw, err := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	id := text("buildId")
	if err != nil || id != hex.EncodeToString(sum[:]) {
		return Running{}, false
	}
	return Running{Installed: Installed{Version: payload.Version, BuildVersion: payload.BuildVersion}, Channel: channel,
		BuildID: id, SourceCommit: payload.SourceCommit, SourceTreeDigest: payload.SourceTreeDigest, Artifact: artifact}, true
}

// ReadSupervised admits the selected owner-beta build. The selection comes
// from outside the package. A manifest can corroborate it, never choose it.
func ReadSupervised(data []byte, expected Running, pin signature.Pin) (Manifest, bool) {
	if len(data) > maxManifestBytes || expected.Channel != OwnerBeta || len(expected.BuildVersion) > 9 {
		return Manifest{}, false
	}
	m, ok := ReadPublished(data, pin)
	if !ok || m.Channel != expected.Channel || m.Version != expected.Version || m.BuildVersion != expected.BuildVersion ||
		m.BuildID != expected.BuildID || m.ArtifactSha256 != expected.Artifact || m.SourceCommit != expected.SourceCommit ||
		m.SourceTreeDigest != expected.SourceTreeDigest {
		return Manifest{}, false
	}
	return m, true
}
