package check

import "strconv"

// Prompt is a closed, Go-produced document bound to the ORIGINAL operation.
// It selects exactly one app/tool. A status prompt carries no argument: a
// cached ChatGPT tool schema may lack checkId, so the Go-minted status nonce
// stays in Go and is never sent to the model.
func Prompt(scope Scope) string {
	switch scope.Mode {
	case Status:
		return "Use the selected " + strconv.Quote(scope.AppName) +
			" app to call computer_connection_status ONCE with no arguments ({})." +
			" Do not call any other tool. Report the observed result briefly."
	case Bootstrap:
		if scope.WorkspaceID == "" {
			return "Use the selected " + strconv.Quote(scope.AppName) +
				" app to call farol_connector_verify_catalogue ONCE with challenge " +
				strconv.Quote(scope.Challenge) +
				". No workspace is configured. Do not read files or run commands. Report the observed result briefly."
		}
		return "Use the selected " + strconv.Quote(scope.AppName) +
			" app to call farol_connector_verify ONCE with challenge " +
			strconv.Quote(scope.Challenge) + " and workspaceId " +
			strconv.Quote(scope.WorkspaceID) +
			". Do not read file contents or run commands. Report the observed result briefly."
	}
	return ""
}
