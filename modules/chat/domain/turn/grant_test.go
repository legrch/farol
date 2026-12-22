package turn

import (
	"slices"
	"testing"
)

type grantAttempt struct {
	Intent     string `json:"intent"`
	Gate       string `json:"gate"`
	Activation string `json:"activation"`
}

type grantRow struct {
	Name     string         `json:"name"`
	Hooks    string         `json:"hooks"`
	Attempts []grantAttempt `json:"attempts"`
	Expect   struct {
		Trace       []string `json:"trace"`
		Dispatches  int      `json:"dispatches"`
		MayHaveSent bool     `json:"mayHaveSent"`
		Result      struct {
			State string  `json:"state"`
			Code  *string `json:"code"`
		} `json:"result"`
	} `json:"expect"`
}

// How a row's words map to the Route. A grant is asked for before every
// attempt, so every row also shows that the Route, not the page's loop, is what
// stops a second Send.
//   - intent "fails" or a gate that denies or fails: the grant is not used and is
//     reported SendWithheld;
//   - hooks "none" (today's Route B): the same grant, with nothing before the
//     dispatch and nothing in the trace for it;
//   - activation: sent, nothingToPress, refused, answerLost and answerUnreadable
//     are SendPressed, SendNothing, SendDeclined, SendLost and SendUnreadable.
//
// The result's codes are the page's own words; its state is held to what the
// Route says may have been sent and to what Settle then releases.
func TestSendGrantRows(t *testing.T) {
	activations := map[string]Activation{
		"sent": SendPressed, "nothingToPress": SendNothing, "refused": SendDeclined,
		"answerLost": SendLost, "answerUnreadable": SendUnreadable,
	}
	for _, row := range routeTable(t).Grant.Rows {
		t.Run(row.Name, func(t *testing.T) {
			route, id, epoch := runningTurn(t, "t", "a")
			trace, dispatches, last := []string{}, 0, ""
			for _, attempt := range row.Attempts {
				next, permit := route.Grant(id, epoch)
				route = next
				if permit != Granted {
					if permit != DeniedSpent {
						t.Fatalf("permit %d", permit)
					}
					continue
				}
				outcome := SendWithheld
				switch row.Hooks {
				case "intentAndGate":
					trace = append(trace, "intent")
					if attempt.Intent == "written" {
						trace = append(trace, "gate")
					}
				case "none":
				default:
					t.Fatalf("unknown hooks %q", row.Hooks)
				}
				if row.Hooks == "none" || attempt.Intent == "written" && attempt.Gate == "allows" {
					known := false
					if outcome, known = activations[attempt.Activation]; !known {
						t.Fatalf("unknown activation %q", attempt.Activation)
					}
					trace, dispatches, last = append(trace, "dispatch"), dispatches+1, attempt.Activation
				}
				next, accepted := route.Report(id, epoch, outcome)
				if !accepted {
					t.Fatal("the report was refused")
				}
				route = next
			}
			want := row.Expect
			if !slices.Equal(trace, want.Trace) || dispatches != want.Dispatches {
				t.Fatalf("trace %v (%d dispatches), want %v (%d)", trace, dispatches, want.Trace, want.Dispatches)
			}
			if route.MayHaveSent(id) != want.MayHaveSent {
				t.Fatalf("may have sent: %v", route.MayHaveSent(id))
			}
			page := Page{State: PageNotSubmitted}
			switch {
			case want.MayHaveSent && last == "sent":
				page.State = PageCompleted
			case want.MayHaveSent:
				page.State = PageUnknown
			}
			states := map[PageState]string{PageCompleted: "completed", PageUnknown: "outcome_unknown", PageNotSubmitted: "failed_before_submit"}
			if states[page.State] != want.Result.State {
				t.Fatalf("result %s, want %s", states[page.State], want.Result.State)
			}
			if _, settlement := route.Settle(id, page); settlement.Release == want.MayHaveSent {
				t.Fatalf("release %v", settlement.Release)
			}
		})
	}
}

func TestGrantRefusals(t *testing.T) {
	running, id, epoch := runningTurn(t, "t", "a")
	outstanding, _ := running.Grant(id, epoch)
	cancelled, _, _ := running.Cancel("t", epoch)
	asked, _, _ := outstanding.Cancel("t", epoch)
	// Nothing to press while a Stop is being asked for opens no new grant.
	retrying, _ := asked.Report(id, epoch, SendNothing)
	lost, _ := running.End(id, EndLost)
	settled, _ := running.Settle(id, Page{State: PageUnknown})
	for name, test := range map[string]struct {
		route Route
		epoch uint64
		want  Permit
	}{
		"allowed":     {running, epoch, Granted},
		"outstanding": {outstanding, epoch, DeniedSpent},
		"cancelled":   {cancelled, epoch, DeniedCancelled},
		"stopAsked":   {retrying, epoch, DeniedCancelled},
		"older":       {running, epoch - 1, DeniedStale},
		"newer":       {running, epoch + 1, DeniedStale},
		"hostEnded":   {lost, epoch, DeniedEnded},
		"settled":     {settled, epoch, DeniedEnded},
		"drained":     {running.Drain(), epoch, DeniedDrained},
	} {
		if _, permit := test.route.Grant(id, test.epoch); permit != test.want {
			t.Errorf("%s: %d, want %d", name, permit, test.want)
		}
	}
	// A refused Stop clicked nothing, so it leaves no fence.
	refusal, _, _ := retrying.Stopped("t", epoch, StopIdle)
	if _, permit := refusal.Grant(id, epoch); permit != Granted {
		t.Errorf("after a refused Stop: %d", permit)
	}
}

func TestReportTakesOnlyTheOutstandingGrant(t *testing.T) {
	running, id, epoch := runningTurn(t, "t", "a")
	if _, accepted := running.Report(id, epoch, SendNothing); accepted {
		t.Fatal("reported without a grant")
	}
	granted, _ := running.Grant(id, epoch)
	if _, accepted := granted.Report(id, epoch+1, SendNothing); accepted {
		t.Fatal("accepted a stale epoch")
	}
	unnamed, accepted := granted.Report(id, epoch, Activation(99))
	if !accepted || !unnamed.MayHaveSent(id) {
		t.Fatal("an unrecognized outcome must leave a Send possible")
	}
	if _, accepted := unnamed.Report(id, epoch, SendNothing); accepted {
		t.Fatal("a later report reopened a possible Send")
	}
}
