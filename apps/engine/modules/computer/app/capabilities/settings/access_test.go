package settings

import (
	"context"
	"testing"
)

func TestGuideReadsThePresentedDocument(t *testing.T) {
	s, _ := open(t, verified(t))
	if got := NewGuide(s).GuideDocument(context.Background()); got == nil || got.Text("computer.computerId") != computerID {
		t.Fatal("missing computer")
	}
}
