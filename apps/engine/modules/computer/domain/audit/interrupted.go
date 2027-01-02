package audit

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"slices"
)

// interrupted is the code of the notice that a command was under way when an
// earlier run ended and that nobody can tell what it did.
const interrupted = "FRESH_SESSION_INTERRUPTED_COMMAND_UNKNOWN"

// Interrupted is that notice, as the desktop recorded it before the core owned
// the log: one unknown start of a command, about no workspace.
func Interrupted(id string, at int64) Entry {
	var duration int64
	code := interrupted
	return Entry{
		ID:         id,
		At:         at,
		Source:     "Setup",
		Kind:       "computer_shell_start",
		Outcome:    "unknown",
		Code:       &code,
		DurationMs: &duration,
	}
}

// NoticeID is the identity of the one notice of the command with this key: a
// UUID of version 8. An identity drawn at random is of version 4.
func NoticeID(key string) string {
	sum := sha256.Sum256([]byte("farol.interrupted-command/1\x00" + key))
	sum[6], sum[8] = sum[6]&0x0f|0x80, sum[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// Noticed reports that a notice of any command is among entries.
func Noticed(entries []Entry) bool {
	return slices.ContainsFunc(entries, isNotice)
}

func isNotice(entry Entry) bool {
	return entry.Code != nil && *entry.Code == interrupted
}

// Unnoticed is the identity of every notice that entries lack, the newest command
// first. Commands tells when each one began, by its key.
//
// A notice is known by its identity, whatever a clock said. Time only decides for
// what has none: a notice of an earlier version stands for each command that
// began before it, or at a time yet to come. For the commands from before cutoff,
// whose own notices the log no longer keeps, any one notice stands.
func Unnoticed(entries []Entry, commands map[string]int64, now, cutoff int64) []string {
	told, earlier, legacy := map[string]bool{}, int64(0), false
	for _, entry := range entries {
		if !isNotice(entry) {
			continue
		}
		told[entry.ID] = true
		if len(entry.ID) != 36 || entry.ID[14] != '8' {
			earlier, legacy = max(earlier, entry.At), true
		}
	}
	keys := make([]string, 0, len(commands))
	for key := range commands {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Or(cmp.Compare(commands[b], commands[a]), cmp.Compare(a, b))
	})
	var missing []string
	for _, key := range keys {
		id, at := NoticeID(key), commands[key]
		if told[id] || legacy && (at <= earlier || at > now) || at < cutoff && len(told) > 0 {
			continue
		}
		told[id] = true
		missing = append(missing, id)
	}
	return missing
}
