package log

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/pkg/fake"
)

func numbered(n int) *document.Object { return document.New(pair("n", float64(n))) }

// arrive waits for the next request of a method.
func (o *owner) arrive(t *testing.T, method string) {
	t.Helper()
	for limit := time.After(10 * time.Second); ; {
		select {
		case got := <-o.arrived:
			if got == method {
				return
			}
		case <-limit:
			t.Fatal("no", method)
		}
	}
}

func fire(t *testing.T, timers *fake.Timers, length time.Duration) {
	t.Helper()
	for limit := time.Now().Add(10 * time.Second); time.Now().Before(limit); time.Sleep(time.Millisecond) {
		for i, asked := range timers.Durations() {
			if asked == length && timers.Fire(i, time.Time{}) {
				return
			}
		}
	}
	t.Fatal("no timer of", length)
}

func TestTheQueueKeepsPlacesForEnds(t *testing.T) {
	one := entry{bytes: 1}
	q := queue{}
	for range queueEntries {
		q.put(one, false)
	}
	if want := queueEntries / endShare; len(q.entries) != queueEntries-want || q.counts.dropped != want || !q.changed {
		t.Error(len(q.entries), q.counts)
	}
	for range queueEntries/endShare + 1 {
		q.put(one, true)
	}
	if len(q.entries) != queueEntries || q.counts.dropped != queueEntries/endShare+1 {
		t.Error(len(q.entries), q.counts)
	}
	q = queue{}
	q.put(entry{bytes: queueBytes - queueBytes/endShare + 1}, false)
	q.put(entry{bytes: queueBytes}, true)
	q.put(one, true)
	if len(q.entries) != 1 || q.counts.dropped != 2 {
		t.Error("bytes", len(q.entries), q.counts)
	}
	q.drop(1)
	if q.bytes != 0 || len(q.entries) != 0 {
		t.Error(q.bytes)
	}
}

func TestABatchIsBounded(t *testing.T) {
	for name, test := range map[string]struct {
		entries int
		bytes   int
		want    int
	}{
		"by count":                 {100, 1, batchEntries},
		"by bytes":                 {3, batchBytes / 2, 2},
		"one too large goes alone": {2, batchBytes + 1, 1},
		"none":                     {0, 0, 0},
	} {
		q := queue{}
		for range test.entries {
			q.put(entry{bytes: test.bytes}, true)
		}
		if got := q.next(); got != test.want {
			t.Errorf("%s: %d", name, got)
		}
	}
}

// What nobody took is sent again; what may have been taken never is.
func TestABatchIsSentAgainOnlyWhereItWasNotTaken(t *testing.T) {
	for name, test := range map[string]struct {
		first  reply
		again  bool
		counts string
	}{
		"never sent": {reply{err: failure.New(failure.Unavailable, "backpressure")}, true, ""},
		"no room": {reply{
			status: "unavailable",
			code:   "handler_backpressure",
		}, true, ""},
		"lost": {reply{err: failure.New(failure.Unknown, "response_timeout")}, false, `"writeFailures":1,"droppedEntries":1,"unrecordedUncertainEntries":1`},
		"refused": {reply{
			status: "refused",
			code:   "no",
		}, false, `"writeFailures":1,"droppedEntries":1,"unrecordedUncertainEntries":1`},
		"other away": {reply{
			status: "unavailable",
			code:   "other",
		}, false, `"writeFailures":1,"droppedEntries":1,"unrecordedUncertainEntries":1`},
		"kept unwritten": {reply{
			status: "ok",
			data:   `{"entries":["unknown"],"saved":false}`,
		}, false, ""},
		"kept and stored": {reply{
			status: "ok",
			data:   `{"entries":["kept"],"saved":true}`,
		}, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOwner()
			o.scripted[methodAppend] = []reply{test.first}
			j, timers, _ := opened(t, o)
			j.record(numbered(1), true)
			o.arrive(t, methodAppend)
			if test.again {
				fire(t, timers, sendAgain)
				o.arrive(t, methodAppend)
			}
			flushed := j.Flush(context.Background(), time.Minute)
			sent := 0
			for _, body := range o.bodies(methodAppend) {
				sent += len(body.List("entries"))
			}
			if want := map[bool]int{
				true:  2,
				false: 1,
			}[test.again]; sent != want {
				t.Errorf("sent %d times", sent)
			}
			if test.counts == "" {
				test.counts = `"writeFailures":0,"droppedEntries":0`
			}
			if !strings.Contains(string(flushed.Diagnostics), test.counts) {
				t.Errorf("%s", flushed.Diagnostics)
			}
		})
	}
}

// Records that come while a batch is under way go in the next one, in order.
func TestBatchesGoOneAtATime(t *testing.T) {
	o := newOwner()
	hold := make(chan struct{})
	o.scripted[methodAppend] = []reply{{status: "ok", data: `{"entries":["kept"],"saved":true}`, hold: hold}}
	j, _, _ := opened(t, o)
	j.record(numbered(0), true)
	o.arrive(t, methodAppend)
	for n := 1; n <= batchEntries+1; n++ {
		j.record(numbered(n), true)
	}
	if got := len(o.bodies(methodAppend)); got != 1 {
		t.Fatal(got, "batches under way")
	}
	close(hold)
	if flushed := j.Flush(context.Background(), time.Minute); !flushed.OK {
		t.Error("not stored")
	}
	var sizes []int
	next := 0.0
	for _, body := range o.bodies(methodAppend) {
		sizes = append(sizes, len(body.List("entries")))
		for _, value := range body.List("entries") {
			if n, _ := value.(*document.Object).Member("n"); n != next {
				t.Fatalf("%v instead of %v", n, next)
			}
			next++
		}
	}
	if len(sizes) != 3 || sizes[1] != batchEntries || sizes[2] != 1 {
		t.Error(sizes)
	}
}

// Nobody waits for a log whose connection ended.
func TestAnEndedConnectionEndsThePump(t *testing.T) {
	o := newOwner()
	o.scripted[methodAppend] = []reply{{err: failure.New(failure.Unavailable, "connector_unavailable")}, {err: failure.New(failure.Unavailable, "connector_unavailable")}}
	close(o.done)
	j, _, _ := opened(t, o)
	j.record(numbered(1), true)
	o.arrive(t, methodAppend)
	if flushed := j.Flush(context.Background(), time.Minute); flushed.OK {
		t.Error("stored without a connection")
	}
}

// A receipt that does not answer every record of the batch proves nothing was
// kept: the records are counted as lost and never sent again.
func TestAnAnswerThatDoesNotFitTheBatchLosesIt(t *testing.T) {
	for name, data := range map[string]string{
		"empty":        `{"entries":[],"saved":true}`,
		"too many":     `{"entries":["kept","kept"],"saved":true}`,
		"unknown word": `{"entries":["recorded"],"saved":true}`,
		"not a word":   `{"entries":[1],"saved":true}`,
		"no saved":     `{"entries":["kept"]}`,
		"saved a text": `{"entries":["kept"],"saved":"true"}`,
		"no entries":   `{"saved":true}`,
	} {
		o := newOwner()
		o.scripted[methodAppend] = []reply{{status: "ok", data: data}}
		j, _, _ := opened(t, o)
		// The pump is kept out, so that the flush itself sends the record.
		j.pumping = true
		j.record(numbered(1), true)
		flushed := j.Flush(context.Background(), time.Minute)
		sent := 0
		for _, body := range o.bodies(methodAppend) {
			sent += len(body.List("entries"))
		}
		if flushed.OK || !strings.Contains(string(flushed.Diagnostics), `"writeFailures":1,"droppedEntries":1`) || sent != 1 {
			t.Errorf("%s: %v %d %s", name, flushed.OK, sent, flushed.Diagnostics)
		}
	}
	for _, word := range []string{"kept", "refused", "unknown"} {
		o := newOwner()
		o.scripted[methodAppend] = []reply{{status: "ok", data: `{"entries":["` + word + `"],"saved":true}`}}
		j, _, _ := opened(t, o)
		j.pumping = true
		j.record(numbered(1), true)
		if flushed := j.Flush(context.Background(), time.Minute); !strings.Contains(string(flushed.Diagnostics), `"droppedEntries":0`) {
			t.Errorf("%s: %s", word, flushed.Diagnostics)
		}
	}
}
