package conversation

import (
	"context"
	"errors"
	"testing"
)

func (a answer) Ready(context.Context) bool {
	return a.err == nil
}

func TestTaskReadyRequiresComputerToAnswerTrue(t *testing.T) {
	ctx := context.Background()
	if New(nil).TaskReady(ctx) || (*Client)(nil).TaskReady(ctx) {
		t.Fatal("missing Computer")
	}
	for _, err := range []error{nil, errors.New("offline")} {
		p := Client{computer: answer{err: err}}
		if p.TaskReady(ctx) != (err == nil) {
			t.Fatal(err)
		}
	}
}
