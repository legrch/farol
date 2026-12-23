package recovery

import "fmt"

// Kind is the kind of one admitted namespace entry.
type Kind uint8

const (
	// File is a private regular file.
	File Kind = iota + 1
	// Directory is a private directory.
	Directory
)

// ComputerNames is the exact top-level inventory of a closed Computer root.
func ComputerNames() map[string]Kind {
	return map[string]Kind{"computer-access.json": File, "computer-access.lock": File, ".mutation-writer.lock": File, "mutations": Directory}
}

// ComputerAside is the one directory a closed Computer root may hold beside its
// inventory: Computer keeps there the journal stage files a killed writer left.
// Recovery never reads it.
const ComputerAside = "mutations-leftovers"

// ChatNames is the exact top-level inventory of a closed Chat root whose
// handoff chain has steps attempt and commit pairs.
func ChatNames(steps int) map[string]Kind {
	names := map[string]Kind{"chat-lifecycle.claim": File, "chat-lifecycle.json": File, "chat-handoff.claim": File, "chat-results": Directory}
	for n := 1; n <= steps; n++ {
		names[fmt.Sprintf("chat-handoff-%04d.attempt", n)] = File
		names[fmt.Sprintf("chat-handoff-%04d.commit", n)] = File
	}
	return names
}
