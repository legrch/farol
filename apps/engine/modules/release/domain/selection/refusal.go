// Package selection holds the pure rules that choose an update: what a release
// list and a release manifest must be, which release follows the installed one,
// which release the installed one is, and whether a package an older Farol kept
// is still an update. It reads values it is given and asks for the next one; it
// never downloads, opens or installs anything.
package selection

// Refusal is why nothing was chosen; the empty one means nothing was refused.
type Refusal string

const (
	InstalledInvalid    Refusal = "invalid_installed_version"
	ReleaseInvalid      Refusal = "invalid_release_metadata"
	CatalogueIncomplete Refusal = "release_catalogue_incomplete"
	ReleaseNotFound     Refusal = "release_not_found"
	ManifestInvalid     Refusal = "invalid_manifest"
	FormatNewer         Refusal = "release_format_newer"
	ReleaseMismatch     Refusal = "release_mismatch"
	WrongProvenance     Refusal = "wrong_provenance"
	AssetMissing        Refusal = "missing_asset"
	Oversize            Refusal = "oversize"
	NetworkFailure      Refusal = "network_failure"

	// A request that ended before it gave a value.
	Interrupted      Refusal = "interrupted"
	PackageMismatch  Refusal = "package_mismatch"
	RateLimited      Refusal = "rate_limited"
	ReleaseWithdrawn Refusal = "release_withdrawn"
	DiskFull         Refusal = "disk_full"
	DownloadTimedOut Refusal = "download_timed_out"
	StageUnavailable Refusal = "stage_unavailable"

	// A kept package that is not offered again.
	RecordInvalid           Refusal = "UPDATE_RECORD_INVALID"
	RetainedManifestInvalid Refusal = "UPDATE_RETAINED_MANIFEST_INVALID"
	RetainedVersionMismatch Refusal = "UPDATE_RETAINED_VERSION_MISMATCH"
)
