package image

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type measure struct {
	err   error
	asked []string
}

func (m *measure) Measure(_ context.Context, path, treeSHA256 string) error {
	m.asked = append(m.asked, path+" "+treeSHA256)
	return m.err
}

func TestAnImageIsVerifiedByAMeasureOfItsOwnEveryTime(t *testing.T) {
	sum := strings.Repeat("a", 64)
	trees := &measure{}
	service := New(trees)
	for range 2 {
		if _, err := service.Verify(context.Background(), VerifyCommand{Path: "/app", TreeSHA256: sum}); err != nil {
			t.Fatal(err)
		}
	}
	if len(trees.asked) != 2 || trees.asked[0] != "/app "+sum {
		t.Fatal(trees.asked)
	}
}

func TestWhatIsNotKnownOrNotMeasuredIsUnverified(t *testing.T) {
	sum := strings.Repeat("a", 64)
	failed := &measure{err: errors.New("synthetic")}
	for name, row := range map[string]struct {
		service *Service
		command VerifyCommand
	}{
		"no service": {command: VerifyCommand{Path: "/app", TreeSHA256: sum}},
		"no measure": {service: New(nil), command: VerifyCommand{Path: "/app", TreeSHA256: sum}},
		"no path":    {service: New(failed), command: VerifyCommand{TreeSHA256: sum}},
		"no digest":  {service: New(failed), command: VerifyCommand{Path: "/app"}},
		"a failure":  {service: New(failed), command: VerifyCommand{Path: "/app", TreeSHA256: sum}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := row.service.Verify(context.Background(), row.command); !errors.Is(err, ErrUnverified) {
				t.Fatal(err)
			}
		})
	}
}
