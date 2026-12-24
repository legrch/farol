package process

import (
	"context"
	"errors"
	"reflect"
	"testing"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
)

func TestPrepareContractHasNoHostAuthoritySelectorOrTranscriptReceipt(t *testing.T) {
	for _, shape := range []reflect.Type{reflect.TypeOf(Invocation{}), reflect.TypeOf(PrepareRequest{})} {
		for i := 0; i < shape.NumField(); i++ {
			switch shape.Field(i).Name {
			case "Executable", "ExecutableSHA256", "Root", "Cwd", "WorkspaceID", "Environment", "OwnerID", "TaskID", "ParticipantID", "Generation", "Lease", "Deadline":
				t.Fatal("untrusted host/authority selector", shape.Field(i).Name)
			}
		}
	}
	shape := reflect.TypeOf(PrepareResponse{})
	for i := 0; i < shape.NumField(); i++ {
		switch shape.Field(i).Name {
		case "Input", "Arguments", "Environment":
			t.Fatal("private command in receipt")
		}
	}
	var nilContract *Contract
	if out, err := nilContract.Prepare(context.Background(), PrepareRequest{}); out != nil || err == nil {
		t.Fatal("nil contract prepared")
	}
}
func TestPrepareContractUnknownStaysDistinctAndDoesNotRetry(t *testing.T) {
	c, n, j, r := newPreparationContract(t)
	n.err = &processsvc.NativeFailure{Unknown: true}
	for i := 0; i < 2; i++ {
		_, err := c.Prepare(context.Background(), r)
		var f *Failure
		if !errors.As(err, &f) || f.Outcome != "outcome_unknown" || f.Retry != "never" {
			t.Fatal(err)
		}
	}
	if n.prepared != 1 || n.spawned != 0 || j.calls != 0 {
		t.Fatal("unknown replayed")
	}
}
