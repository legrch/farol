package thread

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
)

func TestClassifyNamesThePublicCode(t *testing.T) {
	passed := &Failure{Code: "private provider detail"}
	for _, c := range []struct {
		err  error
		code string
	}{
		{task.ErrIdentity, "TASK_IDENTITY_MISMATCH"},
		{task.ErrState, "TASK_STATE_REFUSED"},
		{task.ErrInvalid, "TASK_INPUT_INVALID"},
		{task.ErrUnavailable, "TASK_UNAVAILABLE"},
		{task.ErrUnsupported, "TASK_UNAVAILABLE"},
		{context.Canceled, "TASK_REQUEST_CANCELLED"},
		{context.DeadlineExceeded, "TASK_REQUEST_CANCELLED"},
		{task.ErrUnknown, "TASK_OBSERVATION_UNKNOWN"},
		{errors.New("other"), "TASK_OBSERVATION_UNKNOWN"},
		{passed, passed.Code},
	} {
		if out := Classify(c.err); out.Code != c.code || out.Error() != c.code {
			t.Fatal("classification crossed", c.err, out)
		}
	}
	if Classify(passed) != passed {
		t.Fatal("a published failure was replaced")
	}
}

type observedSource struct {
	thread *client.SelectedThread
	err    error
}

func (s observedSource) OpenSelected(context.Context) (capability.SelectedSource, error) {
	return s, nil
}
func (s observedSource) Select(context.Context, store.SelectedScratch) (capability.SelectedSelection, error) {
	return capability.SelectedSelection{Reader: s}, nil
}
func (observedSource) Close(context.Context) error { return nil }
func (s observedSource) ReadSelected(context.Context, bool) (*client.SelectedThread, error) {
	return s.thread, s.err
}

type emptyDirectory struct{}

func (emptyDirectory) Open(context.Context) (store.SelectedScratch, error) {
	return store.SelectedScratch{}, nil
}
func (emptyDirectory) Close(context.Context, store.SelectedJoins) error { return nil }

func published(t *testing.T, source observedSource) *Contract {
	t.Helper()
	service := selection.New(context.Background(), selection.Dependencies{Scratch: emptyDirectory{}, Profiles: source, Gate: &sync.Mutex{}, AfterFunc: context.AfterFunc, WithTimeout: context.WithTimeout, Now: time.Now})
	t.Cleanup(func() { _, _ = service.Close(context.Background(), selection.CloseCommand{}) })
	return New(service)
}

func TestContractPublishesEveryObservedValue(t *testing.T) {
	thread := &client.SelectedThread{
		Binding: task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "workspace",
			Project:    task.Root{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/git"},
			Writer:     task.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/common"},
			ModelAlias: "alias", Model: "model", Effort: "effort", ConfigDigest: "digest"},
		Reference: task.Reference{SessionID: "session", ThreadID: "thread", TurnID: "turn", InvocationID: "invocation"},
		Lifecycle: task.Completed, Text: "text", Source: "stored", Snapshot: "non_atomic", ResultEvidence: "provider_history", Retained: true,
	}
	out, err := published(t, observedSource{thread: thread}).Read(context.Background(), Request{IncludeResult: true})
	want := &Response{
		Selection: Selection{Binding: control.Binding{Provider: control.Codex, ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "workspace",
			Project:    control.Root{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/git"},
			Writer:     control.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/common"},
			ModelAlias: "alias", Model: "model", Effort: "effort", ConfigDigest: "digest"},
			Reference: control.Reference{SessionID: "session", ThreadID: "thread", TurnID: "turn", InvocationID: "invocation"}},
		Lifecycle: control.Completed, Text: "text", Source: "stored", Snapshot: "non_atomic", ResultEvidence: "provider_history", Retained: true,
	}
	if err != nil || !reflect.DeepEqual(out, want) {
		t.Fatal("observation was not published", out, err)
	}
}

func TestContractClassifiesFailuresAndKeepsAnEmptyAnswer(t *testing.T) {
	out, err := published(t, observedSource{err: task.ErrState}).Read(context.Background(), Request{})
	var failure *Failure
	if out != nil || !errors.As(err, &failure) || failure.Code != "TASK_STATE_REFUSED" {
		t.Fatal("failure was not classified", out, err)
	}
	if out, err := published(t, observedSource{}).Read(context.Background(), Request{}); out != nil || err != nil {
		t.Fatal("an empty answer became data or a refusal", out, err)
	}
	for ctx, code := range map[context.Context]string{nil: "TASK_INPUT_INVALID", context.Background(): "TASK_UNAVAILABLE"} {
		out, err := New(nil).Read(ctx, Request{})
		if out != nil || !errors.As(err, &failure) || failure.Code != code {
			t.Fatal("unselected read was not refused", out, err)
		}
	}
}

func TestReaderFuncPassesTheRequestAndItsAnswerThrough(t *testing.T) {
	want, broken := &Response{Source: "source"}, errors.New("broken")
	var reader Reader = ReaderFunc(func(_ context.Context, in Request) (*Response, error) {
		if !in.IncludeResult {
			return nil, broken
		}
		return want, nil
	})
	if out, err := reader.Read(context.Background(), Request{IncludeResult: true}); out != want || err != nil {
		t.Fatal(out, err)
	}
	if out, err := reader.Read(context.Background(), Request{}); out != nil || err != broken {
		t.Fatal(out, err)
	}
}

func TestTypedNilAndZeroContractRefuseLikeAMissingService(t *testing.T) {
	var missing *selection.Service
	for name, contract := range map[string]*Contract{"typed nil": New(missing), "zero": {}} {
		for ctx, code := range map[context.Context]string{nil: "TASK_INPUT_INVALID", context.Background(): "TASK_UNAVAILABLE"} {
			out, err := contract.Read(ctx, Request{})
			var failure *Failure
			if out != nil || !errors.As(err, &failure) || failure.Code != code {
				t.Fatal(name, out, err)
			}
		}
	}
}
