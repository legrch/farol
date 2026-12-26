package sweep

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// used reads the process table itself: Farol is not installed on Linux, and its
// update suite runs many profiles beside each other, with images of the same names.
// So only what is in this profile counts.
func used(ctx context.Context, profile string) ([]string, error) {
	processes, err := filepath.Glob("/proc/[0-9]*")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, process := range processes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// What cannot be read is another user's, or ended meanwhile.
		open, _ := filepath.Glob(process + "/fd/*")
		for _, link := range append(open, process+"/exe", process+"/cwd") {
			if to, err := os.Readlink(link); err == nil {
				paths = append(paths, to)
			}
		}
		if command, err := os.ReadFile(process + "/cmdline"); err == nil {
			paths = append(paths, string(bytes.ReplaceAll(command, []byte{0}, []byte{' '})))
		}
	}
	return slices.DeleteFunc(paths, func(path string) bool { return !strings.Contains(path, profile+"/") }), nil
}
