package download

import (
	"regexp"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

var digestForm = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Archive is what a release manifest says an archive is.
type Archive struct {
	Size   int64
	SHA256 string
}

// Valid is whether an archive can be that at all.
func (a Archive) Valid() bool {
	return a.Size > 0 && a.Size <= selection.MaxArchiveBytes && digestForm.MatchString(a.SHA256)
}

// Mismatch is why the bytes got are not the archive; nil says that they are.
func (a Archive) Mismatch(got Archive) *Failure {
	switch {
	case got.Size != a.Size:
		return Refuse(selection.ReleaseMismatch, ReasonLength)
	case got.SHA256 != a.SHA256:
		return Refuse(selection.ChecksumMismatch, ReasonVerify)
	}
	return nil
}
