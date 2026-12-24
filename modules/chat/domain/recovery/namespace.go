package recovery

import (
	"fmt"
	"regexp"
	"slices"
)

// Kind is the kind of one admitted namespace entry.
type Kind uint8

const (
	// File is a private regular file.
	File Kind = iota + 1
	// Directory is a private directory.
	Directory
)

// ComputerNames is what a closed Computer root always holds. ComputerExtra says
// what else it may hold; together they are its whole inventory.
func ComputerNames() map[string]Kind {
	return map[string]Kind{"computer-access.json": File, "computer-access.lock": File, ".mutation-writer.lock": File, "mutations": Directory}
}

// computerJournals are what Computer's Access Store adds as the owner uses it:
// the Stop ledger and the connection-check history, the predecessor's check
// journal, and the witness of each.
var computerJournals = []string{
	"computer-stop-prerequisite.json", "computer-stop-prerequisite.present",
	"computer-connection-check-history.json", "computer-connection-check-history.present",
	"computer-connection-check.json", "computer-connection-check.present",
}

// computerUnpublished are the private names under which that store makes a file
// before it is published. A killed write leaves one until the next opening.
var computerUnpublished = regexp.MustCompile(`^\.computer-(?:access|transition|connection-check|connection-check-history|stop-prerequisite)-(?:[0-9a-f]{32}|first)\.tmp$`)

// ComputerExtra says whether a closed Computer root may hold a private file of
// this name beside ComputerNames. Recovery reads none of them.
//
// The transition journal is not among them: no product caller writes it, and
// the mark it puts in the lock already refuses the root.
func ComputerExtra(name string) bool {
	return slices.Contains(computerJournals, name) || computerUnpublished.MatchString(name)
}

// computerPairs are the journals of that store with the witness of each, and
// the private name of a first write where this release makes one.
var computerPairs = []struct{ journal, witness, first string }{
	{"computer-stop-prerequisite.json", "computer-stop-prerequisite.present", ".computer-stop-prerequisite-first.tmp"},
	{"computer-connection-check-history.json", "computer-connection-check-history.present", ".computer-connection-check-history-first.tmp"},
	// The predecessor's journal, which nothing finishes.
	{"computer-connection-check.json", "computer-connection-check.present", ""},
}

// ComputerPaired says, by name alone, whether the journals and witnesses among
// names are ones Computer's store can open again. It refuses for good a journal
// without its witness, and a witness without its journal or the first write that
// an opening names as it.
func ComputerPaired(names []string) bool {
	for _, pair := range computerPairs {
		journal, witness := slices.Contains(names, pair.journal), slices.Contains(names, pair.witness)
		if journal && !witness || witness && !journal && !slices.Contains(names, pair.first) {
			return false
		}
	}
	return true
}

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
