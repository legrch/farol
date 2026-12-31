package drain

import (
	"context"
	"testing"
)

func TestCloseIsToldLastHowItEnded(t *testing.T) {
	var told []error
	c := New(Dependencies{Once: func(release func() error) error { return release() }, WithTimeout: context.WithTimeout,
		Stopped: func(closed error) { told = append(told, closed) }})
	if err := c.Close(); err != nil || len(told) != 1 || told[0] != nil {
		t.Fatal(err, told)
	}
}
