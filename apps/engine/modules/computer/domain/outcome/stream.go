package outcome

import (
	"bytes"
	"encoding/base64"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// window is one part of a command's stream.
type window struct {
	// length is how much of it the caller has now.
	length int
	// skipped is what the part starts with that only continues a character.
	skipped int
	// text is the part as text, and plain says that it is.
	text  string
	plain bool
}

// cut ends a part at a character's edge, as text and as bytes, so that the next
// read does not start inside one. A finished stream has no next read, and a
// character it ends inside shows as U+FFFD.
func cut(part []byte, offset uint64, more bool) window {
	var w window
	for offset > 0 && w.skipped < 3 && w.skipped < len(part) && !utf8.RuneStart(part[w.skipped]) {
		w.skipped++
	}
	whole := len(part)
	for i := len(part) - 1; i >= w.skipped && i >= len(part)-3; i-- {
		if !utf8.RuneStart(part[i]) {
			continue
		}
		width := 1
		switch lead := part[i]; {
		case lead >= 0xF0:
			width = 4
		case lead >= 0xE0:
			width = 3
		case lead >= 0xC0:
			width = 2
		}
		if i+width > len(part) {
			whole = i
		}
		break
	}
	if w.length = len(part); more {
		w.length = whole
	}
	body := part[w.skipped:whole]
	if w.plain = !bytes.Contains(body, []byte{0}) && utf8.Valid(body); w.plain {
		w.text = string(document.Replaced(part[w.skipped:max(w.skipped, w.length)]))
	}
	return w
}

// elsewhere is what Git says of a .git file whose repository it cannot open,
// which is what one outside the approved folders looks like to a command. A path
// in quotes is one that the command itself named, with --git-dir or GIT_DIR.
var elsewhere = regexp.MustCompile(`(?:^|[\n\r\x{2028}\x{2029}])fatal: (?:gitfile does not point to a valid repository|not a git repository): (?:[^']|$)`)

// command is what a command wrote as the caller reads it, and what there is to
// say about it.
func command(source *document.Object) (*document.Object, []string) {
	data := source
	running := source.Text("state") == "running"
	unknown := source.Text("state") == "unknown"
	// Unconfirmed, and the command's own process has not ended: more may come.
	perhaps := unknown && source.Text("rootState") == "running"
	if source.Text("state") == "exited" && source.Text("groupCleanup") == "confirmed" && source.Text("descendantCleanup") == "unverified" &&
		!source.Flag("cancelRequested") && !source.Flag("authorityLost") && !source.Flag("timedOut") && !source.Flag("endedLeftRunning") {
		data = data.Without("descendantCleanup")
	}
	var notes, unread []string
	repository := false
	for _, stream := range []string{"stdout", "stderr"} {
		if dropped := source.Text(stream + "Dropped"); Decimal(dropped) > 0 {
			notes = append(notes, "The first "+dropped+" bytes of "+stream+" were dropped. Offsets still count from the start.")
		}
		part, _ := base64.StdEncoding.DecodeString(source.Text(stream + "Base64"))
		offset, total := Decimal(source.Text(stream+"Offset")), Decimal(source.Text(stream+"Bytes"))
		more := Decimal(source.Text(stream+"Next")) < total
		w := cut(part, offset, more || running || perhaps)
		data = data.With(stream+"Next", strconv.FormatUint(offset+uint64(w.length), 10))
		if w.plain {
			data = data.Without(stream+"Base64").With(stream, w.text)
			repository = repository || elsewhere.MatchString(w.text)
			if w.skipped > 0 {
				notes = append(notes, stream+" starts with "+strconv.Itoa(w.skipped)+" bytes (0x80 to 0xBF) left out of the text: the rest of a character, or binary data.")
			}
		} else {
			data = data.With(stream+"Base64", base64.StdEncoding.EncodeToString(part[:w.length]))
			notes = append(notes, stream+" is not text: it is in "+stream+"Base64 as bytes.")
		}
		if more {
			unread = append(unread, strconv.FormatUint(total-offset-uint64(w.length), 10)+" more bytes of "+stream)
		}
	}
	note := func(when bool, words string) {
		if when {
			notes = append(notes, words)
		}
	}
	note(repository, "Git could not open the repository that a .git file names. Farol reads only approved folders: if that repository is outside them, the .git file is not broken, so change nothing in it. The owner can add the repository's folder in Setup → Workspaces and check access to it; committing needs Read & write there.")
	note(source.Flag("endedLeftRunning"), "The command ended with processes of its own still running, and Farol ended them: none of them runs now.")
	if len(unread) > 0 {
		notes = slices.Insert(notes, 0, "Partial: "+strings.Join(unread, " and ")+" are not here (64 KiB of each a call). Read on from stdoutNext and stderrNext before saying how the command went.")
	}
	if running {
		notes = slices.Insert(notes, 0, "Partial: the command is still running. Call computer_shell_read again from stdoutNext and stderrNext.")
	}
	note(source.Flag("outputLimitReached"), "Farol stopped the command when its output reached 4 MiB; the rest was not kept.")
	note(source.Flag("timedOut"), "Farol stopped the command at its time limit: it did not finish.")
	note(source.Flag("authorityLost"), "Farol stopped the command because its access ended: it did not finish.")
	switch {
	case !unknown:
	case source.Text("rootState") == "exited":
		note(true, "The command ended with the exitCode or exitSignal shown; only the end of all it started is not confirmed. Do not start it again.")
	case perhaps:
		note(true, "Farol cannot tell how the command stands: it may still be running. Do not start it again; call computer_shell_read again from stdoutNext and stderrNext.")
	default:
		note(true, "How the command ended is not known: do not start it again; say it is unconfirmed.")
	}
	return data, notes
}

// Decimal is a count of the wire; one beyond 64 bits is the largest there is.
func Decimal(text string) uint64 {
	number, _ := strconv.ParseUint(text, 10, 64)
	return number
}
