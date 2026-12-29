package check

import "strconv"

// Prompt is the closed text of one app verification. It selects exactly one app
// and one tool; workspaceID is empty where no folder is configured.
func Prompt(appName, workspaceID, challenge string) string {
	if workspaceID == "" {
		return "Use the selected " + strconv.Quote(appName) +
			" app to call farol_connector_verify_catalogue ONCE with challenge " +
			strconv.Quote(challenge) +
			". No workspace is configured. Do not read files or run commands. Report the observed result briefly."
	}
	return "Use the selected " + strconv.Quote(appName) +
		" app to call farol_connector_verify ONCE with challenge " +
		strconv.Quote(challenge) + " and workspaceId " +
		strconv.Quote(workspaceID) +
		". Do not read file contents or run commands. Report the observed result briefly."
}
