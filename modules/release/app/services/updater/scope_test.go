package updater

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/release/app/port"
)

// fullRequest sets every field of a request, including every optional pointer.
func fullRequest() port.HelperRequest {
	presentation, location := "sidecar-only", "legacy"
	return port.HelperRequest{
		Schema: "farol.installed-update/1", Action: "apply", Home: "/disposable-fixture-home", OperationID: strings.Repeat("1", 32),
		Source: port.HelperBuild{Digest: "d1", Version: "v1", BuildID: "b1"}, Target: port.HelperBuild{Digest: "d2", Version: "v2", BuildID: "b2"},
		Drain: port.HelperDrain{Status: "reconciled", AcceptedSource: "b1", AcceptedTarget: "b2"},
		PID:   1234, ProcessStart: "birth", WaitSeconds: 30, Relaunch: true,
		RelaunchPresentation: &presentation, InstallLocation: &location,
		Predecessor:   &port.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "t", LastQuitSHA256: "q", StateIdentity: port.HelperIdentity{Device: "11", Inode: "12"}},
		LeaseIdentity: &port.HelperIdentity{Device: "11", Inode: "13"},
	}
}

// leaves calls visit with a fresh deep copy of r and the addressable value of
// each comparable leaf field in it, reached through every struct and pointer.
func leaves(t *testing.T, r port.HelperRequest, visit func(path string, copy *port.HelperRequest, leaf reflect.Value)) {
	t.Helper()
	var walk func(path string, typ reflect.Type, get func(*port.HelperRequest) reflect.Value)
	walk = func(path string, typ reflect.Type, get func(*port.HelperRequest) reflect.Value) {
		switch typ.Kind() {
		case reflect.Struct:
			for i := 0; i < typ.NumField(); i++ {
				i := i
				walk(path+"."+typ.Field(i).Name, typ.Field(i).Type, func(c *port.HelperRequest) reflect.Value { return get(c).Field(i) })
			}
		case reflect.Pointer:
			walk(path+"*", typ.Elem(), func(c *port.HelperRequest) reflect.Value { return get(c).Elem() })
		case reflect.String, reflect.Int, reflect.Int64, reflect.Bool:
			c := requestCopy(r)
			visit(path, &c, get(&c))
		default:
			t.Fatalf("%s: field kind %s is not covered by this test", path, typ.Kind())
		}
	}
	walk("HelperRequest", reflect.TypeOf(r), func(c *port.HelperRequest) reflect.Value { return reflect.ValueOf(c).Elem() })
}

// sameRequest compares EVERY field of the request: a change to any single
// leaf, behind any optional pointer, or the presence of any pointer, is a
// different request, exactly as reflect.DeepEqual decides.
func TestSameRequestComparesEveryField(t *testing.T) {
	r := fullRequest()
	if !sameRequest(r, requestCopy(r)) || !sameRequest(r, r) {
		t.Fatal("identical requests differ")
	}
	count := 0
	leaves(t, r, func(path string, c *port.HelperRequest, leaf reflect.Value) {
		count++
		switch leaf.Kind() {
		case reflect.String:
			leaf.SetString(leaf.String() + "x")
		case reflect.Int, reflect.Int64:
			leaf.SetInt(leaf.Int() + 1)
		case reflect.Bool:
			leaf.SetBool(!leaf.Bool())
		}
		if sameRequest(r, *c) || sameRequest(*c, r) || reflect.DeepEqual(r, *c) {
			t.Fatalf("%s: a changed field compared equal", path)
		}
	})
	if count != 26 {
		t.Fatalf("%d leaf fields; update this test when HelperRequest changes", count)
	}
	value := reflect.ValueOf(r)
	for i := 0; i < value.NumField(); i++ {
		if value.Field(i).Kind() != reflect.Pointer {
			continue
		}
		c := requestCopy(r)
		reflect.ValueOf(&c).Elem().Field(i).SetZero()
		name := value.Type().Field(i).Name
		if sameRequest(r, c) || sameRequest(c, r) {
			t.Fatalf("%s: an absent pointer compared equal", name)
		}
		d := requestCopy(c)
		if !sameRequest(c, d) {
			t.Fatalf("%s: two absent pointers differ", name)
		}
	}
}

// requestCopy shares no pointer with its source.
func TestRequestCopySharesNothing(t *testing.T) {
	r := fullRequest()
	c := requestCopy(r)
	if !reflect.DeepEqual(r, c) {
		t.Fatal("copy differs")
	}
	*c.RelaunchPresentation, *c.InstallLocation = "changed", "changed"
	c.Predecessor.Kind, c.LeaseIdentity.Inode = "changed", "changed"
	if !reflect.DeepEqual(r, fullRequest()) {
		t.Fatal("a copy aliased its source")
	}
	empty := requestCopy(port.HelperRequest{})
	if !reflect.DeepEqual(empty, port.HelperRequest{}) {
		t.Fatal("an empty request gained a field")
	}
}

// begin refuses an ended scope, a retained uncertainty and a second
// consumption; end joins every already-entered call before it returns.
func TestStateBeginsEndsAndJoins(t *testing.T) {
	s := testState(state{})
	if err := s.begin(true); err != nil {
		t.Fatal(err)
	}
	if err := s.begin(true); err == nil || uncertainOf(t, err) {
		t.Fatal("second consumption accepted", err)
	}
	if err := s.begin(false); err != nil {
		t.Fatal("a non-consuming call refused", err)
	}
	ended := make(chan struct{})
	go func() { s.end(); close(ended) }()
	select {
	case <-ended:
		t.Fatal("end returned before the entered calls")
	case <-time.After(20 * time.Millisecond):
	}
	s.done()
	select {
	case <-ended:
		t.Fatal("end returned before the last entered call")
	case <-time.After(20 * time.Millisecond):
	}
	s.done()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("end never joined")
	}
	if err := s.begin(false); err == nil {
		t.Fatal("an ended scope accepted a call")
	}
	cause := errors.New("private")
	u := testState(state{})
	u.retainUnknown(cause)
	u.retainUnknown(nil)
	if err := u.begin(false); !errors.Is(err, cause) || !uncertainOf(t, err) {
		t.Fatal("retained uncertainty lost", err)
	}
	if err := u.unknown(); !errors.Is(err, cause) || !uncertainOf(t, err) {
		t.Fatal("unknown lost", err)
	}
	// end with no entered call returns at once, also when repeated.
	idle := testState(state{})
	idle.end()
	idle.end()
}

// Concurrent entered calls are all joined by end.
func TestStateEndJoinsConcurrentCalls(t *testing.T) {
	s := testState(state{})
	var wg sync.WaitGroup
	release := make(chan struct{})
	for i := 0; i < 8; i++ {
		if err := s.begin(false); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() { defer wg.Done(); <-release; s.done() }()
	}
	ended := make(chan struct{})
	go func() { s.end(); close(ended) }()
	close(release)
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("end never joined")
	}
	wg.Wait()
}

func TestHelperWithoutStateRefuses(t *testing.T) {
	var h helper
	if err := h.unknown(); err == nil || !uncertainOf(t, err) {
		t.Fatal("a stateless helper is not unknown")
	}
	h.retainUnknown(errors.New("x")) // Must not panic.
	if err := h.reverify(context.Background(), port.HelperRequest{}); err == nil || uncertainOf(t, err) {
		t.Fatal("a stateless reverify accepted", err)
	}
	if err := h.withFiles(context.Background(), nil); err == nil {
		t.Fatal("a stateless borrow accepted")
	}
	if _, err := h.execute(context.Background()); err == nil {
		t.Fatal("a stateless execute accepted")
	}
	logTo(nil, "phase", "code") // Must not panic.
}

func uncertainOf(t *testing.T, err error) bool {
	t.Helper()
	var f *port.UpdaterFailure
	if !errors.As(err, &f) {
		t.Fatalf("not an updater failure: %#v", err)
	}
	return f.Uncertain()
}
