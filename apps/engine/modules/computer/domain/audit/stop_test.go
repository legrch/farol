package audit

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
)

func TestTheStopOfTheCoreIsOneLifecycle(t *testing.T) {
	const first, second, lifecycle = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003"
	start := Stopping(first, lifecycle, 1000)
	want := `{"id":"` + first + `","at":1000,"source":"You","kind":"hub.stop","target":{},"outcome":"pending","code":null,"durationMs":0,"lifecycle":{"id":"` + lifecycle + `","phase":"started"}}`
	if got := string(fields.Marshal(start)); got != want {
		t.Fatal(got)
	}
	for confirmed, end := range map[bool]string{
		true:  `"outcome":"done","code":null,"durationMs":250`,
		false: `"outcome":"unknown","code":"OPERATION_OUTCOME_UNKNOWN","durationMs":250`,
	} {
		want := `{"id":"` + second + `","at":1250,"source":"You","kind":"hub.stop","target":{},` + end + `,"lifecycle":{"id":"` + lifecycle + `","phase":"observed"}}`
		if got := string(fields.Marshal(Stopped(start, second, 1250, confirmed))); got != want {
			t.Fatal(got)
		}
	}
	for _, entry := range []Entry{start, Stopped(start, second, 1250, true), Stopped(start, second, 1250, false)} {
		if _, ok := Recorded(fields.Marshal(entry), nil, nil); !ok {
			t.Fatal("not admitted as a recorded entry")
		}
	}
	if start.Lifecycle.Phase != "started" || start.Outcome != "pending" {
		t.Fatal("the start was changed")
	}
}
