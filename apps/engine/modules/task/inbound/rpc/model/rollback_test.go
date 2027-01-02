package model

import (
	"context"
	"testing"

	modelsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

type result modelsvc.RollbackResult

func (r result) Rollback(context.Context, modelsvc.RollbackCommand) (*modelsvc.RollbackResult, error) {
	return (*modelsvc.RollbackResult)(&r), nil
}

func TestReceipt(t *testing.T) {
	for _, answer := range []result{{
		Status: "done",
		Block:  true,
	}, {
		Status:    "done",
		Selection: true,
	}, {
		Status: "refused",
		Code:   "MODEL_CONFIG_SYMLINK",
	}, {
		Status: "unknown",
		Code:   "MODEL_CONFIG_ROLLBACK_FAILED",
	}} {
		got, err := New(answer).Rollback(t.Context(), &taskv1.ModelRollback{})
		if err != nil || got.Status != answer.Status || got.GetCode() != answer.Code || got.GetProviderBlockRestored() != answer.Block || got.GetProviderSelectionRestored() != answer.Selection || (got.Code == nil) != (answer.Status == "done") {
			t.Fatal(got, err)
		}
	}
}
