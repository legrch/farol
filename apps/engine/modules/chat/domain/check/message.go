// Package check has the rules of the check that the owner starts by hand: one
// message that asks ChatGPT to use the selected app, and what it asks for.
package check

import "fmt"

// Kind is what the message asks ChatGPT to do.
type Kind string

const (
	// Connection only asks for the status of the connection.
	Connection Kind = "connection"
	// Deep also asks for a file of this check's own to be made, read, edited
	// and removed.
	Deep Kind = "deep"
)

// Valid says whether there is a message of this kind.
func (k Kind) Valid() bool { return k == Connection || k == Deep }

const status = "Use the selected %[1]s app to call computer_connection_status once. Report the observed result briefly; do not read or change files."

const tools = "" +
	"Run a manual Deep test using the selected %[1]s app. " +
	"List approved workspaces and choose the first available yourself; if none is available, stop. " +
	"Exercise connection status and bounded file listing and reading without opening secrets or unrelated personal data. " +
	"Where the existing grant permits, create only the new uniquely named root-level file farol-deep-test-%[2]s.txt with computer_workspace_write and expectedSha256: null (create-only). " +
	"Do not list or read that nonexistent test path before creating it, and do not create a directory. " +
	"If creation is refused, stop without changing the operation ID. " +
	"After confirmed creation, read only this new file and test edit with its returned exact SHA-256. " +
	"For shell smoke, where granted, run only bounded pwd and printf checks in the selected workspace. " +
	"Treat cleanup as a separate case: only if this run's create and edit outcomes are known, the exact file path and current contents are confirmed, no external writer is expected, and the current write grant allows it, you may use Shell with write:true and pinned /bin/rm on that one exact path. " +
	"Use a separate operation ID and observe its original result; do not use globs or recursive removal. " +
	"After known success, verify the target is absent and any test canary is preserved. " +
	"A pre-removal check is not an atomic compare-and-delete against external writers. " +
	"If these conditions are not met, leave the file and report cleanup NOT RUN. " +
	"Never modify or delete pre-existing items, bypass permissions or confirmations, or retry a refused or uncertain effect. " +
	"Never clean up after an unknown effect. " +
	"Stop on any unknown outcome. " +
	"Report shell smoke and cleanup separately as PASS, FAIL, or NOT RUN, and report each other capability with observed evidence and limitations; do not claim full success when a case was not run."

// Message is what ChatGPT is asked through the named app. The file it may make
// carries the identity of the check.
func Message(kind Kind, app, id string) string {
	if kind == Connection {
		return fmt.Sprintf(status, app)
	}
	return fmt.Sprintf(tools, app, id)
}
