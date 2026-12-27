// Package identity validates bounded, already-read app identity documents.
// It performs no I/O and does not establish signing or release provenance.
package identity

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// Code is a stable refusal classification. Errors contain no document content.
type Code string

const (
	InvalidInput   Code = "identity_input"
	Canceled       Code = "identity_canceled"
	Limit          Code = "identity_limit"
	InvalidPlist   Code = "identity_plist"
	InvalidJSON    Code = "identity_json"
	BundleMismatch Code = "bundle_identity"
	BuildMismatch  Code = "build_identity"
)

// Error is a classified refusal; Code is safe to expose to an adapter.
type Error struct{ Code Code }

func (e *Error) Error() string { return string(e.Code) }
func refusal(c Code) error     { return &Error{Code: c} }

const (
	bundle      = "io.github.legrch.farol"
	maxDocument = 65536
	maxDepth    = 128
	maxUnits    = 65536
	maxDecoded  = 1 << 20
)

type budget struct {
	ctx          context.Context
	units, bytes int
}

func (b *budget) check() error {
	if b.ctx.Err() != nil {
		return refusal(Canceled)
	}
	return nil
}
func (b *budget) add(units, size int) error {
	if err := b.check(); err != nil {
		return err
	}
	if units < 0 || size < 0 || units > maxUnits-b.units || size > maxDecoded-b.bytes {
		return refusal(Limit)
	}
	b.units += units
	b.bytes += size
	return nil
}
func (b *budget) node(depth int) error {
	if depth > maxDepth {
		return refusal(Limit)
	}
	return b.add(1, 0)
}

// Verify checks the fixed preview bundle, short plist version, and three exact
// build JSON strings. Unknown fields are validated and accepted. Each document
// is 1..65536 bytes. Each parser bounds nesting at 128, nodes plus edges at 65536,
// and decoded scalar bytes at 1 MiB. Binary shared objects are counted once,
// references individually; cached subtree heights still enforce every path.
// XML supports UTF-8 (optional BOM) and BOM-marked UTF-16, standard plist values,
// and the inert standard Apple DOCTYPE. Other DTDs/encodings are refused. Binary
// supports bplist00 scalars, arrays and dictionaries, including UID; unsupported
// markers, overlapping object extents, cycles and nonfinite reals refuse.
// Bounded gaps/padding are inert; every offset-table object is validated.
// These limits and strict duplicate/Unicode validation tighten plistlib/json.
func Verify(ctx context.Context, infoPlist, buildIdentity []byte, version, buildID string) error {
	return verify(ctx, infoPlist, buildIdentity, version, buildID, "")
}

// VerifyRelease additionally binds a release manifest's build number to both
// identity documents in the already verified application tree.
func VerifyRelease(ctx context.Context, infoPlist, buildIdentity []byte, version, buildID, buildVersion string) error {
	if buildVersion == "" {
		return refusal(InvalidInput)
	}
	return verify(ctx, infoPlist, buildIdentity, version, buildID, buildVersion)
}

func verify(ctx context.Context, infoPlist, buildIdentity []byte, version, buildID, buildVersion string) error {
	if ctx == nil {
		return refusal(InvalidInput)
	}
	if ctx.Err() != nil {
		return refusal(Canceled)
	}
	if !utf8.ValidString(version) || utf8.RuneCountInString(version) == 0 || utf8.RuneCountInString(version) > 128 || len(buildID) != 64 {
		return refusal(InvalidInput)
	}
	for _, c := range buildID {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return refusal(InvalidInput)
		}
	}
	if len(infoPlist) == 0 || len(buildIdentity) == 0 || len(infoPlist) > maxDocument || len(buildIdentity) > maxDocument {
		return refusal(Limit)
	}
	if err := verifyBundle(ctx, infoPlist, version, buildVersion); err != nil {
		return err
	}
	j, err := parseJSON(buildIdentity, &budget{ctx: ctx})
	if err != nil {
		return err
	}
	v, ok := j.(map[string]any)
	if !ok {
		return refusal(InvalidJSON)
	}
	if v["bundleId"] != bundle || v["version"] != version || v["buildId"] != buildID {
		return refusal(BuildMismatch)
	}
	if buildVersion != "" && v["buildVersion"] != buildVersion {
		return refusal(BuildMismatch)
	}
	if ctx.Err() != nil {
		return refusal(Canceled)
	}
	return nil
}

func verifyBundle(ctx context.Context, infoPlist []byte, version, buildVersion string) error {
	p, err := parsePlist(infoPlist, &budget{ctx: ctx})
	if err != nil {
		return err
	}
	m, ok := p.(map[string]any)
	if !ok {
		return refusal(InvalidPlist)
	}
	short, _, _ := strings.Cut(version, "-")
	if m["CFBundleIdentifier"] != bundle || m["CFBundleShortVersionString"] != short {
		return refusal(BundleMismatch)
	}
	if buildVersion != "" && m["CFBundleVersion"] != buildVersion {
		return refusal(BundleMismatch)
	}
	return nil
}

// VerifySource checks the installed build under the caller's independent
// approval. The input is the same bounded pair observed in the tree walk.
func VerifySource(ctx context.Context, infoPlist, buildIdentity []byte, version, buildID, artifact string) (selection.Running, error) {
	if ctx == nil {
		return selection.Running{}, refusal(InvalidInput)
	}
	if len(infoPlist) == 0 || len(infoPlist) > maxDocument || len(buildIdentity) == 0 || len(buildIdentity) > maxDocument {
		return selection.Running{}, refusal(Limit)
	}
	raw, err := parseJSON(buildIdentity, &budget{ctx: ctx})
	if err != nil {
		return selection.Running{}, err
	}
	object, _ := raw.(map[string]any)
	running, ok := selection.ReadIdentity(object, artifact)
	if !ok || running.Version != version || running.BuildID != buildID {
		return selection.Running{}, refusal(BuildMismatch)
	}
	if err = verifyBundle(ctx, infoPlist, running.Version, running.BuildVersion); err != nil {
		return selection.Running{}, err
	}
	if ctx.Err() != nil {
		return selection.Running{}, refusal(Canceled)
	}
	return running, nil
}
