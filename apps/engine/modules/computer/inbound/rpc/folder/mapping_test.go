package folder

import (
	"context"
	"errors"
	"testing"
	"time"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/pkg/invocation"
)

func TestAnAnswerIsReadForACallerThatLeft(t *testing.T) {
	gone, leave := context.WithCancel(t.Context())
	leave()
	server := New(nil, nil, func(ctx context.Context) (*computerv1.SettingsState, error) {
		return &computerv1.SettingsState{}, ctx.Err()
	}, Admissions{})
	if state, err := server.shown(gone); state == nil || err != nil {
		t.Fatal(state, err)
	}
}

func TestACallIsBoundedOnlyByADeadlineItTakes(t *testing.T) {
	until := time.UnixMilli(time.Now().Add(10 * time.Second).UnixMilli())
	call, done, err := bounded(t.Context(), uint64(until.UnixMilli()))
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if got, ok := call.Deadline(); !ok || !got.Equal(until) {
		t.Fatal(got, ok)
	}
	for _, millis := range []uint64{0, uint64(time.Now().Add(20 * time.Second).UnixMilli()), ^uint64(0)} {
		if _, _, err := bounded(t.Context(), millis); !errors.Is(err, invocation.ErrRequest) {
			t.Fatal(millis, err)
		}
	}
}

func TestAnEmptyTextIsLeftOut(t *testing.T) {
	if optional("") != nil || *optional("x") != "x" {
		t.Fatal("optional")
	}
}
