// Package recovery fences pending startup and opens the terminal handoff store.
package recovery

import "path/filepath"

// Pending suffixes the selected root's name to form the sibling pending intent.
const Pending = ".empty-recovery.pending"

// PendingPath returns the sibling intent for a selected root.
func PendingPath(root string) string {
	return filepath.Join(filepath.Dir(root), filepath.Base(root)+Pending)
}
