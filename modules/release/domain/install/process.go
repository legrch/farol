package install

import (
	"strconv"
	"strings"
)

// Classify refuses a process inventory ("pid name" lines) that shows a
// production Farol process other than self. The inventory is conservative: a
// malformed line or a short Farol or Electron title that resolve cannot turn
// into an executable path is unknown. resolve returns "" for a process that
// has exited since the inventory.
func Classify(output string, self int, resolve func(int) (string, error)) error {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		separator := strings.IndexAny(line, " \t")
		if separator < 1 {
			return New(ProcessObservationUnknown)
		}
		pid, err := strconv.Atoi(line[:separator])
		name := strings.TrimSpace(line[separator:])
		if err != nil || pid < 1 || name == "" {
			return New(ProcessObservationUnknown)
		}
		if pid == self {
			continue
		}
		// ps may report a short Electron primary or helper title instead of
		// its executable path. Resolve every Farol/Electron short candidate;
		// the title alone cannot distinguish production from Dev or another app.
		lowerTitle := strings.ToLower(name)
		if !strings.HasPrefix(name, "/") && name != "Farol" && name != "farol-backend" && (strings.HasPrefix(lowerTitle, "electron") || strings.HasPrefix(lowerTitle, "farol")) {
			resolved, e := resolve(pid)
			if e != nil {
				return New(ProcessObservationUnknown)
			}
			// A PID may exit after ps; only the resolver can confirm that case.
			if resolved == "" {
				continue
			}
			name = resolved
		}
		if strings.Contains(name, "/Farol Dev.app/") || strings.Contains(name, "/Farol Owner Preview.app/") {
			continue
		}
		lower := strings.ToLower(name)
		if strings.Contains(lower, "/farol.app/") || strings.Contains(lower, "/launch-farol.app/") || strings.Contains(name, "/installed-execution/") || base(name) == "farol-backend" || base(name) == "Farol" {
			return New(ProductionStillRunning)
		}
	}
	return nil
}

// base is filepath.Base for slash-separated paths, which a pure package cannot
// import: the last element after trailing slashes are removed, "." for an
// empty path and "/" for a path of slashes only.
func base(path string) string {
	if path == "" {
		return "."
	}
	for len(path) > 0 && path[len(path)-1] == '/' {
		path = path[:len(path)-1]
	}
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		path = path[i+1:]
	}
	if path == "" {
		return "/"
	}
	return path
}
