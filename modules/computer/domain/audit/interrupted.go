package audit

import "slices"

// interrupted is the code of the notice that a command was under way when an
// earlier run ended and that nobody can tell what it did.
const interrupted = "FRESH_SESSION_INTERRUPTED_COMMAND_UNKNOWN"

// Interrupted is that notice, as the desktop recorded it before the core owned
// the log: one unknown start of a command, about no workspace.
func Interrupted(id string, at int64) Entry {
	var duration int64
	code := interrupted
	return Entry{ID: id, At: at, Source: "Setup", Kind: "computer_shell_start", Outcome: "unknown", Code: &code, DurationMs: &duration}
}

// Noticed reports that the notice is among entries.
func Noticed(entries []Entry) bool {
	return slices.ContainsFunc(entries, func(entry Entry) bool { return entry.Code != nil && *entry.Code == interrupted })
}
