//go:build !darwin

package desktop

import (
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"io"
	"os"
)

var errChannelUnavailable = errors.New("desktop_lifetime_channel_unavailable")

// Channel is never available: no launcher keeps a helper on this platform.
type Channel struct{}

var _ client.HelperLifetime = (*Channel)(nil)

// NewChannel owns both files, as on macOS, and closes them.
func NewChannel(send, receive *os.File) *Channel {
	for _, file := range []*os.File{send, receive} {
		if file != nil {
			_ = file.Close()
		}
	}
	return &Channel{}
}

func (*Channel) Available() bool { return false }

func (*Channel) Retain(context.Context, release.HelperRequest, release.HelperSelfIdentity) error {
	return errChannelUnavailable
}

func Run(_ string, _ []string, _ *os.File, _ *os.File, diagnostics io.Writer, _ func(client.DesktopLifetimeBinding, int, int64) bool) int {
	_, _ = io.WriteString(diagnostics, "desktop_launcher_unsupported\n")
	return 78
}
