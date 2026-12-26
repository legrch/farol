package selection

import (
	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

const maxHandleUnits = 4096

// Running is the build that asks, as measured in its slot: Artifact is
// the digest of the installed tree.
type Running struct {
	Installed
	Channel                                           Channel
	BuildID, SourceCommit, SourceTreeDigest, Artifact string
}

// Saved is a ready record as its reader decoded it. Manifest is still the exact
// JSON; Operation and Preparation are the targets of the work it names.
type Saved struct {
	Handle                 string
	Manifest               []byte
	Operation, Preparation *Target
	Helper, Released       bool
}

// Target is the build an operation installs.
type Target struct{ Digest, Version, BuildID string }

// Kept is a package that an earlier run or an older Farol saved as ready.
type Kept struct {
	Handle   string
	Manifest Manifest
	// Engaged is whether an operation, a preparation or a helper refers to the
	// package, or its archive was given up.
	Engaged bool
}

// Readmit reads what a ready record says of its package. The record holds no
// authority: the package must still be verified under its handle before it is
// offered.
func Readmit(saved Saved, pin signature.Pin) (Kept, Refusal) {
	manifest, ok := ReadManifest(saved.Manifest, pin)
	if !ok || saved.Handle == "" || document.Units(saved.Handle) > maxHandleUnits {
		return Kept{}, RetainedManifestInvalid
	}
	// Whatever the package was prepared for must be this package.
	this := Target{Digest: manifest.ArtifactSha256, Version: manifest.Version, BuildID: manifest.BuildID}
	for _, target := range []*Target{saved.Operation, saved.Preparation} {
		if target != nil && *target != this {
			return Kept{}, RetainedManifestInvalid
		}
	}
	engaged := saved.Operation != nil || saved.Preparation != nil || saved.Helper || saved.Released
	return Kept{Handle: saved.Handle, Manifest: manifest, Engaged: engaged}, ""
}

// Superseded reports whether the running build is this package or a later one,
// so that the package may be given up unused. Only a package nothing refers to
// and no download still names can be.
func (k Kept) Superseded(running Running, downloading bool) bool {
	m := k.Manifest
	if k.Engaged || downloading || m.Repository != repository || m.Channel != running.Channel || !running.valid() {
		return false
	}
	order, _ := Compare(m.Version, running.Version)
	if order < 0 {
		return decimal(m.BuildVersion, running.BuildVersion) < 0
	}
	return order == 0 && m.BuildVersion == running.BuildVersion && m.BuildID == running.BuildID &&
		m.SourceCommit == running.SourceCommit && m.SourceTreeDigest == running.SourceTreeDigest &&
		m.ArtifactSha256 == running.Artifact
}

// Offered refuses a package that is no update of the running build.
func (k Kept) Offered(running Running) Refusal {
	if !running.Precedes(k.Manifest) {
		return RetainedVersionMismatch
	}
	return ""
}
