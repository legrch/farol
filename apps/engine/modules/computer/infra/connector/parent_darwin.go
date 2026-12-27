package connector

// connectorParent is where the engine makes every listener's private root, as
// pkg/socket does on macOS.
const connectorParent = "/private/tmp"

// macOS protects /private/tmp itself; the root below it is checked on its own.
func qualifiedParent() bool { return true }
