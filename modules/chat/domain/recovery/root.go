// Package recovery holds the pure rules of Chat's closed-profile recovery
// maintenance. It performs no IO.
package recovery

import "strings"

// DevRoot reports whether root is the Go core state root of the Dev namespace,
// ".../Farol Dev/farol-state/go-core" or ".../Farol DEV/farol-state/go-core".
// Disposable qualification uses the same layout under a private parent. The
// caller first requires a valid profile path (absolute, clean, bounded); the
// namespace alone grants no authority.
func DevRoot(root string) bool {
	if base(root) != "go-core" {
		return false
	}
	state := dir(root)
	if base(state) != "farol-state" {
		return false
	}
	name := base(dir(state))
	return name == "Farol Dev" || name == "Farol DEV"
}

// InstalledRoot reports whether root is the Go core state root of the
// installed product, ".../io.github.legrch.farol/farol-state/go-core", the
// same physical layout as production startup. The caller first requires a
// valid profile path.
func InstalledRoot(root string) bool {
	if base(root) != "go-core" {
		return false
	}
	state := dir(root)
	return base(state) == "farol-state" && base(dir(state)) == "io.github.legrch.farol"
}

// base and dir are filepath.Base and filepath.Dir for the absolute, clean
// paths the callers admit: the last element, and everything before it.
func base(path string) string {
	if path == "/" {
		return path
	}
	return path[strings.LastIndex(path, "/")+1:]
}

func dir(path string) string {
	i := strings.LastIndex(path, "/")
	if i <= 0 {
		return "/"
	}
	return path[:i]
}
