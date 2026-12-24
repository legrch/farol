package shell

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"unicode/utf8"

	nativeprocess "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/profile"
)

// LaunchMaximumBytes bounds the private launch payload.
const LaunchMaximumBytes = 256 * 1024

// ErrLaunch is refused launch metadata; it discloses no cause.
var ErrLaunch = errors.New("shell: launch metadata refused")

// Launch is what the host already fixed about this child.
type Launch struct {
	BuildID, ProfileID, HostLifetimeID, ChildLaunchID, Home string
	SettingsMutations                                       bool
}

// Private inherited-host payload. Field spelling deliberately follows the Go
// support values; no renderer, MCP body, environment or runtime file is a source.
// The verified packaged host must supply independently accepted support and
// attest its dependency closure. This channel binds a launch; it is not an issuer.
type launchPayload struct {
	Schema, BuildID, ProfileID, HostLifetimeID, ChildLaunchID string
	Support                                                   nativeprocess.RootScopedPlatformSupport
	WatchdogSourceBase64                                      string
}

// DecodeLaunch turns the payload of one launch into shell Config. It performs no
// IO. valid accepts an operation-style identifier, as the desktop wire does.
func DecodeLaunch(raw []byte, launch Launch, valid func(string) bool) (*Config, error) {
	if len(raw) == 0 || len(raw) > LaunchMaximumBytes || ipc.ValidateJSON(raw) != nil ||
		!ipc.CanonicalFields(raw, reflect.TypeFor[launchPayload]()) ||
		!launch.SettingsMutations || !valid(launch.HostLifetimeID) || !valid(launch.ChildLaunchID) {
		return nil, ErrLaunch
	}
	var payload launchPayload
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&payload) != nil || decoder.Decode(new(any)) != io.EOF || payload.Schema != "farol-shell-launch/1" ||
		payload.BuildID != launch.BuildID || payload.ProfileID != launch.ProfileID || payload.HostLifetimeID != launch.HostLifetimeID || payload.ChildLaunchID != launch.ChildLaunchID ||
		payload.Support.ProtectedBundle == nil {
		return nil, ErrLaunch
	}
	bundle := payload.Support.ProtectedBundle
	if !profile.ValidPath(bundle.Path) || payload.Support.Backend.Path != filepath.Join(bundle.Path, "Contents/Resources/app/farol-backend") ||
		payload.Support.Watchdog.Path != filepath.Join(bundle.Path, "Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron") {
		return nil, ErrLaunch
	}
	source, err := base64.StdEncoding.Strict().DecodeString(payload.WatchdogSourceBase64)
	if err != nil || len(source) == 0 || len(source) > 64*1024 || !utf8.Valid(source) || base64.StdEncoding.EncodeToString(source) != payload.WatchdogSourceBase64 {
		return nil, ErrLaunch
	}
	digest := sha256.Sum256(source)
	if hex.EncodeToString(digest[:]) != payload.Support.WatchdogSourceSHA256 {
		return nil, ErrLaunch
	}
	return &Config{RuntimeID: launch.ChildLaunchID, Home: launch.Home, Support: payload.Support,
		Watchdog: nativeprocess.WatchdogSelection{Executable: payload.Support.Watchdog, Source: source, SourceSHA256: payload.Support.WatchdogSourceSHA256}}, nil
}
