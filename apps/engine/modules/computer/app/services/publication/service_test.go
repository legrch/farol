package publication

import (
	"errors"
	"testing"
)

func TestNewRequiresEveryPort(t *testing.T) {
	h := &harness{}
	full := h.dependencies()
	for name, edit := range map[string]func(*Dependencies){
		"effects":     func(d *Dependencies) { d.Effects = nil },
		"projection":  func(d *Dependencies) { d.Projection = nil },
		"fence":       func(d *Dependencies) { d.Fence = nil },
		"state":       func(d *Dependencies) { d.State = nil },
		"claims":      func(d *Dependencies) { d.Claims = nil },
		"store":       func(d *Dependencies) { d.Store = nil },
		"codec":       func(d *Dependencies) { d.Codec = nil },
		"identity":    func(d *Dependencies) { d.Identity = nil },
		"clock":       func(d *Dependencies) { d.Clock = nil },
		"timers":      func(d *Dependencies) { d.Timers = nil },
		"ids":         func(d *Dependencies) { d.NewID = nil },
		"unavailable": func(d *Dependencies) { d.Unavailable = nil },
		"unknown":     func(d *Dependencies) { d.PublicationUnknown = nil },
	} {
		d := full
		edit(&d)
		if s, err := New(d); !errors.Is(err, errDependencies) || s != nil {
			t.Fatal(name, err)
		}
	}
	d := full
	d.Claims = func(Gate, func() bool) (Claims, error) { return nil, nil }
	if s, err := New(d); !errors.Is(err, errDependencies) || s != nil {
		t.Fatal("nil claim set", err)
	}
	failed := errors.New("claims")
	d.Claims = func(Gate, func() bool) (Claims, error) { return nil, failed }
	if s, err := New(d); !errors.Is(err, failed) || s != nil {
		t.Fatal("claim set failure", err)
	}
}
