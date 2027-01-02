package folder

import (
	"context"
	"testing"

	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	"github.com/legrch/farol/gen/computer/v1"
)

func TestObserveGuideNeverStartsAnAbsentRun(t *testing.T) {
	s := New(nil, nil, nil, guidesvc.New(guidesvc.Deps{}))
	if _, err := s.ObserveGuide(context.Background(), &computer.FolderObserveGuideRequest{}); err == nil {
		t.Fatal("missing operation")
	}
	a, err := s.ObserveGuide(context.Background(), &computer.FolderObserveGuideRequest{OperationId: "missing"})
	if err != nil || a.GetState() != "unknown" || a.GetOperationId() != "missing" {
		t.Fatal(a, err)
	}
}
