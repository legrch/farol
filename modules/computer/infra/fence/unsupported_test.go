//go:build !linux

package fence

import (
	"context"
	"errors"
	"testing"
)

func TestNoFenceMeansNoCommand(t *testing.T) {
	var refused *Refusal
	if p, err := Start(context.Background(), Launch{Plan: samplePlan()}); p != nil || !errors.As(err, &refused) || refused.Reason != Confined {
		t.Fatal(p, err)
	}
	if _, err := Survey(context.Background()); !errors.As(err, &refused) {
		t.Fatal(err)
	}
	if _, err := Tools(context.Background()); !errors.As(err, &refused) {
		t.Fatal(err)
	}
	if Run([]string{"supervise"}) != 2 || Supported {
		t.Fatal("the hidden mode ran")
	}
	var p *Process
	if result, err := p.Wait(); err == nil || result != (Result{}) || p.Kill() == nil {
		t.Fatal(result, err)
	}
}
