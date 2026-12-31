package folder

import "path/filepath"

// canonical follows every link on the way to root.
func canonical(root string) (string, error) {
	return filepath.EvalSymlinks(root)
}
