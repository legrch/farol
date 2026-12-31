package audit

import "path/filepath"

// folderName is the folder under the state directory that holds the log.
const folderName = "operations"

// Folder is the folder of the log under the state directory.
func Folder(state string) string {
	return filepath.Join(state, folderName)
}
