package session

import "path/filepath"

// folderName is the folder under the state directory that holds the store.
const folderName = "context-continuity"

// Folder is the folder of the store under the state directory.
func Folder(state string) string {
	return filepath.Join(state, folderName)
}
