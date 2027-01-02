package output

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestStableLogicalIdentityAndBoundedPrivateCandidate(t *testing.T) {
	original := New(8, "old-user", "old-reply")
	if _, _, err := original.Accept("old-user"); err != domain.ErrOutputCorrelation {
		t.Fatal("old user accepted")
	}
	accepted, _, err := original.Accept("user")
	if err != nil {
		t.Fatal(err)
	}
	one, duplicate, err := accepted.Block("user", "reply", "segment", "same")
	if err != nil || duplicate {
		t.Fatal(err)
	}
	if original.accepted || accepted.Text() != "" {
		t.Fatal("candidate changed earlier state")
	}
	redraw, duplicate, err := one.Block("user", "reply", "segment", "same")
	if err != nil || !duplicate || redraw.Text() != "same" {
		t.Fatal("redraw duplicated")
	}
	two, _, err := one.Block("user", "reply", "segment-2", "same")
	if err != nil || two.Text() != "samesame" {
		t.Fatal("equal paragraph lost")
	}
	if _, _, err := two.Block("user", "reply", "segment-3", "x"); err != domain.ErrOutputCapacity {
		t.Fatal("byte bound absent")
	}
	if _, _, err := one.Block("user", "reply", "segment", "changed"); err != domain.ErrOutputChanged {
		t.Fatal("committed mutation accepted")
	}
	for _, value := range []string{"other", "old-reply", strings.Repeat("x", 121), string([]byte{255})} {
		if _, _, err := one.Block("user", value, "different", "x"); err != domain.ErrOutputCorrelation {
			t.Fatalf("reply %q accepted", value)
		}
	}
	complete, err := two.Finish("user", "reply")
	if err != nil || !complete.complete {
		t.Fatal(err)
	}
	if _, dup, err := complete.Block("user", "reply", "segment-2", "same"); err != nil || !dup {
		t.Fatal("terminal redraw lost")
	}
	if _, _, err := complete.Block("user", "reply", "new", "x"); err != domain.ErrOutputCorrelation {
		t.Fatal("late block appended")
	}
}

func TestStateCorrelatesAnEventWithTheHeldTurn(t *testing.T) {
	accepted := State{
		userID:   "user",
		accepted: true,
	}
	replying := State{
		userID:   "user",
		replyID:  "reply",
		accepted: true,
	}
	complete := State{
		userID:   "user",
		replyID:  "reply",
		accepted: true,
		complete: true,
	}
	for name, c := range map[string]struct {
		state   State
		user    string
		reply   string
		repeats bool
		names   bool
		ends    bool
	}{
		"nothing accepted":       {State{}, "other", "other", false, false, true},
		"accepted, no reply yet": {accepted, "user", "reply", false, false, true},
		"accepted, other turn":   {accepted, "other", "", false, false, false},
		"accepted, turn only":    {accepted, "user", "", false, true, true},
		"replying":               {replying, "user", "reply", false, true, true},
		"replying, other reply":  {replying, "user", "other", false, false, false},
		"replying, no reply":     {replying, "user", "", false, false, false},
		"replying, other turn":   {replying, "other", "reply", false, false, false},
		"complete":               {complete, "user", "reply", true, true, true},
		"complete, other turn":   {complete, "other", "reply", false, false, false},
		"complete, other reply":  {complete, "user", "other", false, false, false},
	} {
		if got := c.state.Repeats(c.user, c.reply); got != c.repeats {
			t.Error(name, "repeats", got)
		}
		if got := c.state.Names(c.user, c.reply); got != c.names {
			t.Error(name, "names", got)
		}
		if got := c.state.Ends(c.user, c.reply); got != c.ends {
			t.Error(name, "ends", got)
		}
	}
}

func TestAnEarlierFailureCannotEndTheNextQuestion(t *testing.T) {
	waiting := New(64, "previous", "old-reply")
	if !waiting.Ends("", "") || waiting.Ends("previous", "") || waiting.Ends("", "old-reply") {
		t.Fatal("late failure before acceptance")
	}
	accepted, _, err := waiting.Accept("current")
	if err != nil || accepted.Ends("current", "old-reply") || !accepted.Ends("current", "") {
		t.Fatal("late failure before the first block", err)
	}
}
