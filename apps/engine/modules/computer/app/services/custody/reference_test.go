package custody

import (
	"context"
	"errors"
	"testing"
)

func (f *fake) Reference() (string, error) {
	if f.statusErr != nil {
		return "", f.statusErr
	}
	return "file:/keys/control-plane-api-key", nil
}

func TestReferenceNamesTheSavedKeyAlone(t *testing.T) {
	ctx := context.Background()
	s, f := service(t)
	f.stored = false
	absent, err := s.Reference(ctx, ReferenceQuery{})
	if err != nil || absent.Stored || absent.Reference != "" {
		t.Fatalf("%+v %v", absent, err)
	}
	f.stored, f.sweepErr = true, errors.New("busy")
	named, err := s.Reference(ctx, ReferenceQuery{})
	if err != nil || !named.Stored || named.Reference != "file:/keys/control-plane-api-key" {
		t.Fatalf("%+v %v", named, err)
	}
	f.statusErr = errors.New("unsafe")
	refused, err := s.Reference(ctx, ReferenceQuery{})
	if !errors.Is(err, f.statusErr) || refused.Stored {
		t.Fatalf("%+v %v", refused, err)
	}
	if f.swept != 3 {
		t.Fatal("the copies of a store that died were looked for", f.swept)
	}
}
