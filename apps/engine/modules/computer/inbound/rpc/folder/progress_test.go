package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

func TestObserveGuideNeverStartsAnAbsentRun(t *testing.T) {
	s := New(nil, nil, nil, Admissions{Guide: guide.New(guide.Dependencies{})})
	if _, err := s.ObserveGuide(context.Background(), &computerv1.FolderObserveGuideRequest{}); err == nil {
		t.Fatal("missing operation")
	}
	a, err := s.ObserveGuide(context.Background(), &computerv1.FolderObserveGuideRequest{OperationId: "missing"})
	if err != nil || a.GetState() != "unknown" || a.GetOperationId() != "missing" {
		t.Fatal(a, err)
	}
}
