package boot

import "github.com/legrch/farol/pkg/profile"

// The profile qualification lives in pkg/profile. These forwarders keep the
// composition root's established names without owning any of its decisions.

type (
	ProfileBinding = profile.Binding
	NativeRoot     = profile.Root
	ProfileCode    = profile.Code
	ProfileFailure = profile.Failure
)

const (
	ProfileInvalid        = profile.Invalid
	ProfileRefused        = profile.Refused
	ProfileUnavailable    = profile.Unavailable
	ProfileUnsupported    = profile.Unsupported
	ProfileCleanupUnknown = profile.CleanupUnknown

	profileOpenFlags = profile.OpenFlags
)

// QualifiedProfile copies share one descriptor owner. The zero value and nil
// retain nothing, exactly like the qualification they wrap.
type QualifiedProfile struct{ owner *profile.Qualified }

func QualifyProfile(binding ProfileBinding) (*QualifiedProfile, error) {
	owner, err := profile.Qualify(binding)
	if err != nil {
		return nil, err
	}
	return &QualifiedProfile{owner: owner}, nil
}

func (q *QualifiedProfile) retained() *profile.Qualified {
	if q == nil {
		return nil
	}
	return q.owner
}
func (q *QualifiedProfile) Roots() (NativeRoot, NativeRoot, error) { return q.retained().Roots() }
func (q *QualifiedProfile) TaskRoot() (NativeRoot, error)          { return q.retained().TaskRoot() }
func (q *QualifiedProfile) Close() error                           { return q.retained().Close() }

func profileFailure(code ProfileCode) error     { return profile.Fail(code) }
func validProfileBinding(b ProfileBinding) bool { return profile.ValidBinding(b) }
func validProfilePath(path string) bool         { return profile.ValidPath(path) }
