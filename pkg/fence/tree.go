package fence

import (
	"strconv"
	"strings"
	"time"
)

const (
	// grace is what an ordinary process gets between TERM and KILL, as on macOS.
	grace = 500 * time.Millisecond
	// patience is how long the engine waits for the end of a tree. After it the
	// tree is reported as not clean, and the supervisor goes on without it.
	patience = 5 * time.Second
)

// verdict is what the supervisor does next.
type verdict int

const (
	idle verdict = iota
	// terminate asks the tree to end.
	terminate
	// kill ends every direct child; what they leave becomes a direct child.
	kill
	// clean ends the supervision with no process left.
	clean
	// abandoned tells the engine, once, that processes would not go.
	abandoned
)

// tree decides the end of one command's processes. The supervisor is the
// reaper of all of them: an orphan of any depth becomes its child, so having no
// child left proves that nothing of the command is left.
type tree struct {
	exited   bool
	stopping bool
	asked    bool
	told     bool
	// alone is a command that ended before any stop: nothing stops it any more.
	alone bool
	// left is such a command that left processes behind.
	left  bool
	since time.Time
}

// end notes the end of the command.
func (t *tree) end() {
	t.exited, t.alone = true, !t.stopping
}

// stop begins the one stop; a second request joins it. It answers false where
// the command had ended by itself: what it left is ended without a stop.
func (t *tree) stop(now time.Time) bool {
	if t.alone {
		return false
	}
	t.begin(now)
	return true
}

func (t *tree) begin(now time.Time) {
	if !t.stopping {
		t.stopping, t.since = true, now
	}
}

// next takes whether the supervisor has no child left.
func (t *tree) next(now time.Time, empty bool) verdict {
	if empty {
		return clean
	}
	if t.exited {
		// The command ended and left processes behind; they end with it.
		t.left = t.alone
		t.begin(now)
	}
	switch {
	case !t.stopping:
		return idle
	case !t.asked:
		t.asked = true
		return terminate
	case !t.told && now.Sub(t.since) >= patience:
		t.told = true
		return abandoned
	case now.Sub(t.since) >= grace:
		return kill
	}
	return idle
}

// parentOf reads the parent from a process's stat line. The name before it may
// hold any byte, so the last parenthesis ends it.
func parentOf(stat string) (int, bool) {
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return 0, false
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 2 {
		return 0, false
	}
	parent, err := strconv.Atoi(fields[1])
	return parent, err == nil
}
