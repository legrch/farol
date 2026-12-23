//go:build unix

package tunnel

import (
	"path/filepath"
	"strings"
	"time"
)

// profile is the one profile name the connector configures and runs.
const profile = "farol"

const safePath = "/usr/bin:/bin:/usr/sbin:/sbin"

// command is one execution of the tunnel-client with its closed environment.
type command struct {
	path        string
	arguments   []string
	directory   string
	environment []string
	timeout     time.Duration
}

// command runs executable in the private root with nothing inherited from this
// process.
func (s *Supervisor) command(executable string, arguments []string, timeout time.Duration) command {
	return command{
		path: executable, arguments: arguments, directory: s.config.Root, timeout: timeout,
		environment: []string{
			"PATH=" + filepath.Dir(executable) + ":" + safePath,
			"HOME=" + s.config.Home,
			"TMPDIR=" + s.config.Temp,
			"TUNNEL_CLIENT_STATE_DIR=" + stateRoot(s.config.Root),
			"NO_COLOR=1",
			"TERM=dumb",
			"LANG=en_US.UTF-8",
			"LC_ALL=en_US.UTF-8",
		},
	}
}

func runArguments(profiles, healthURLFile, pidFile string) []string {
	return []string{
		"run",
		"--profile", profile,
		"--profile-dir", profiles,
		"--health.listen-addr", "127.0.0.1:0",
		"--health.url-file", healthURLFile,
		"--pid.file", pidFile,
		"--log.format", "json",
		"--log.level", "info",
	}
}

func absolute(path string) bool {
	return filepath.IsAbs(path) && !strings.ContainsRune(path, 0)
}
