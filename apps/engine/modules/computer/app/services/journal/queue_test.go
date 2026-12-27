package journal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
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
	for name, test := range map[string]struct{ entries, bytes, want int }{
		"by count": {100, 1, batchEntries}, "by bytes": {3, batchBytes / 2, 2}, "one too large goes alone": {2, batchBytes + 1, 1}, "none": {0, 0, 0},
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
		"never sent":      {reply{err: failure.New(failure.Unavailable, "backpressure")}, true, ""},
		"no room":         {reply{status: "unavailable", code: "handler_backpressure"}, true, ""},
		"lost":            {reply{err: failure.New(failure.Unknown, "response_timeout")}, false, `"writeFailures":1,"droppedEntries":1,"unrecordedUncertainEntries":1`},
		"refused":         {reply{status: "refused", code: "no"}, false, `"writeFailures":1,"droppedEntries":1,"unrecordedUncertainEntries":1`},
		"other away":      {reply{status: "unavailable", code: "other"}, false, `"writeFailures":1,"droppedEntries":1,"unrecordedUncertainEntries":1`},
		"kept unwritten":  {reply{status: "ok", data: `{"entries":["unknown"],"saved":false}`}, false, ""},
		"kept and stored": {reply{status: "ok", data: `{"entries":["kept"],"saved":true}`}, false, ""},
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
			_, counts, _ := j.Flush(context.Background(), time.Minute)
			sent := 0
			for _, body := range o.bodies(methodAppend) {
				sent += len(body.List("entries"))
			}
			if want := map[bool]int{true: 2, false: 1}[test.again]; sent != want {
				t.Errorf("sent %d times", sent)
			}
			if test.counts == "" {
				test.counts = `"writeFailures":0,"droppedEntries":0`
			}
			if !strings.Contains(string(counts), test.counts) {
				t.Errorf("%s", counts)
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
	if _, _, stored := j.Flush(context.Background(), time.Minute); !stored {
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

func TestAFlushSaysWhetherAllIsStored(t *testing.T) {
	for name, test := range map[string]struct {
		append, flush []reply
		want          bool
	}{
		"stored":          {nil, nil, true},
		"not saved":       {nil, []reply{{status: "ok", data: `{"saved":false,"drained":true}`}}, false},
		"not drained":     {nil, []reply{{status: "ok", data: `{"saved":true,"drained":false}`}}, false},
		"refused":         {nil, []reply{{status: "refused"}}, false},
		"lost":            {nil, []reply{{err: failure.New(failure.Unknown, "lost")}}, false},
		"a record lost":   {[]reply{{status: "refused"}}, nil, false},
		"a record unkept": {[]reply{{status: "ok", data: `{"entries":["unknown"],"saved":true}`}}, nil, false},
	} {
		o := newOwner()
		o.scripted[methodAppend], o.scripted[methodFlush] = test.append, test.flush
		j, _, _ := opened(t, o)
		// The pump is kept out, so that the flush itself sends the record.
		j.pumping = true
		j.record(numbered(1), true)
		if _, _, got := j.Flush(context.Background(), time.Minute); got != test.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestAFlushAsksAgainUntilItIsTaken(t *testing.T) {
	o := newOwner()
	o.scripted[methodFlush] = []reply{{status: "unavailable", code: "capability_unavailable"}}
	j, timers, _ := opened(t, o)
	stored := make(chan bool, 1)
	go func() { _, _, got := j.Flush(context.Background(), time.Minute); stored <- got }()
	fire(t, timers, flushAgain)
	if !<-stored || len(o.bodies(methodFlush)) != 2 {
		t.Error(len(o.bodies(methodFlush)))
	}
}

// A flush gives up at its end and leaves the batch under way alone.
func TestAFlushIsBounded(t *testing.T) {
	o := newOwner()
	hold := make(chan struct{})
	o.scripted[methodAppend] = []reply{{status: "ok", data: `{"entries":["kept"],"saved":true}`, hold: hold}}
	j, _, _ := opened(t, o)
	ends, end := context.WithCancel(context.Background())
	j.deps.WithTimeout = func(context.Context, time.Duration) (context.Context, context.CancelFunc) { return ends, end }
	j.record(numbered(1), true)
	o.arrive(t, methodAppend)
	end()
	if _, _, stored := j.Flush(context.Background(), time.Minute); stored {
		t.Error("stored")
	}
	close(hold)
	j.deps.WithTimeout = context.WithTimeout
	if _, counts, stored := j.Flush(context.Background(), time.Minute); !stored || len(o.bodies(methodAppend)) != 1 || !strings.Contains(string(counts), `"droppedEntries":0`) {
		t.Errorf("%s", counts)
	}
}

func TestCloseStoresWhatIsLeftAndTakesNoMore(t *testing.T) {
	o := newOwner()
	j, _, _ := opened(t, o)
	j.record(numbered(1), true)
	j.Close(context.Background())
	j.Begin(client.JournalCall{})(ok())
	last := o.bodies(methodFlush)
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(last) != 1 || !last[0].Flag("closing") || j.queue.counts.dropped != 2 || len(j.queue.entries) != 0 {
		t.Errorf("%d flushes, %+v", len(last), j.queue)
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
	if _, _, stored := j.Flush(context.Background(), time.Minute); stored {
		t.Error("stored without a connection")
	}
}

// A pump that comes to run only after the close sends nothing.
func TestNothingIsSentAfterTheClose(t *testing.T) {
	o := newOwner()
	j, _, _ := opened(t, o)
	j.Close(context.Background())
	j.Begin(client.JournalCall{})(ok())
	j.mu.Lock()
	j.pump()
	j.mu.Unlock()
	for limit := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		j.mu.Lock()
		pumping := j.pumping
		j.mu.Unlock()
		if !pumping {
			break
		}
		if time.Now().After(limit) {
			t.Fatal("the pump goes on")
		}
	}
	if sent := o.bodies(methodAppend); len(sent) != 0 {
		t.Errorf("%d batches after the close", len(sent))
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
		_, counts, stored := j.Flush(context.Background(), time.Minute)
		sent := 0
		for _, body := range o.bodies(methodAppend) {
			sent += len(body.List("entries"))
		}
		if stored || !strings.Contains(string(counts), `"writeFailures":1,"droppedEntries":1`) || sent != 1 {
			t.Errorf("%s: %v %d %s", name, stored, sent, counts)
		}
	}
	for _, word := range []string{"kept", "refused", "unknown"} {
		o := newOwner()
		o.scripted[methodAppend] = []reply{{status: "ok", data: `{"entries":["` + word + `"],"saved":true}`}}
		j, _, _ := opened(t, o)
		j.pumping = true
		j.record(numbered(1), true)
		if _, counts, _ := j.Flush(context.Background(), time.Minute); !strings.Contains(string(counts), `"droppedEntries":0`) {
			t.Errorf("%s: %s", word, counts)
		}
	}
}
