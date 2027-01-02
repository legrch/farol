// dev-control accepts one JSON request on stdin (EOF required), no arguments,
// and emits one bounded JSON response. The caller owns its wall-clock timeout.
//
// Inspect: {"action":"inspect","pid":123}, optionally with the same exact
// executable/appPath/profilePath tuple to qualify the kernel command without exposing it.
// Signal: {"action":"signal","pid":123,"uid":501,"token":"<retained token>",
// "signal":"SIGTERM","executable":"<writer>/node_modules/electron/dist/
// Electron.app/Contents/MacOS/Electron","appPath":"<writer>/_output/build/app/main.cjs",
// "profilePath":"<owned-app-data>/Farol Dev"}
//
// Only present responses carry top-level pid, uid and token. Qualified inspect
// also proves the exact executable, absolute entrypoint and profile against the
// kernel. The launcher must independently correlate the private run marker.
// A token is process-lifetime evidence, not authorization to stop arbitrary work.
package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
)

const (
	maxRequestBytes    = 32768
	maxResponseBytes   = 32768
	maxPID             = 1<<31 - 1
	maxProcArgsBytes   = 1 << 20
	devElectronSuffix  = "/_output/dev-runtime/Farol Dev.app/Contents/MacOS/Electron"
	coreElectronSuffix = "/_output/dev-core/Contents/Frameworks/Farol Dev.app/Contents/MacOS/Electron"
	coreAppPath        = "_output/dev-core/Contents/Resources/app/main.cjs"
	electronSuffix     = "/node_modules/electron/dist/Electron.app/Contents/MacOS/Electron"
	relativeAppPath    = "_output/build/app/main.cjs"
)

type identity struct {
	PID   int    `json:"pid"`
	UID   uint32 `json:"uid"`
	Token string `json:"token"`
}

type response struct {
	Status          string `json:"status"`
	Reason          string `json:"reason,omitempty"`
	CommandVerified bool   `json:"commandVerified,omitempty"`
	Executable      string `json:"executable,omitempty"`
	AppPath         string `json:"appPath,omitempty"`
	ProfilePath     string `json:"profilePath,omitempty"`
	*identity
}

// These tiny seams permit pure tests; constructing nativePorts performs no I/O.
type ports struct {
	supported bool
	inspect   func(int) response
	command   func(request) response
	signal    func(request) response
}

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdin, os.Stdout, nativePorts()))
}

func runCLI(args []string, input io.Reader, output io.Writer, p ports) int {
	r := response{
		Status: "error",
		Reason: "INVALID_REQUEST",
	}
	code := 2
	if len(args) == 0 {
		data, err := io.ReadAll(io.LimitReader(input, maxRequestBytes+1))
		if err == nil && len(data) <= maxRequestBytes {
			if q, err := parseRequest(data); err == nil {
				r = execute(q, p)
				code = 1
				if r.Status == "present" || r.Status == "absent" || r.Status == "sent" {
					code = 0
				}
			}
		}
	}
	data, err := json.Marshal(r)
	if err != nil || len(data)+1 > maxResponseBytes {
		return 1
	}
	data = append(data, '\n')
	if n, err := output.Write(data); err != nil || n != len(data) {
		return 1
	}
	return code
}

var errInvalidRequest = errors.New("invalid request")
