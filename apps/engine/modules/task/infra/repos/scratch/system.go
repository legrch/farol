//go:build darwin || linux

package scratch

import (
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// The existing physical-profile boundary owns descriptor-relative no-follow
// opens, physical spelling checks, stat mapping and checked original closes,
// and says what each gives on Darwin and on Linux. The exclusive mkdirat below
// is the same guarantee on both.
type native struct {
	profile.Native
}

var _ System = native{}

func nativeSystem() System {
	return native{}
}

func (native) Name() (string, error) {
	name, err := descriptor.Name("farol-codex-read-", 16, "")
	if err != nil {
		return "", fail(Unavailable)
	}
	return name, nil
}

func (native) Mkdir(parent int, name string) error {
	// Exactly one exclusive mkdir. EEXIST, EINTR and all other failures are
	// sticky; no preexisting child is adopted and no permissions are repaired.
	return profile.IOFailure(unix.Mkdirat(parent, name, 0700))
}
