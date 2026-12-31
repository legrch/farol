//go:build unix

package filesystem

import (
	"os"
)

// Versions lists one directory, one level.
func (Executables) Versions(directory string) []string {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}
