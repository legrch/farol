//go:build !darwin && !linux

package mutation

import (
	"context"
	"testing"
)

func TestClosedEmptyInspectionUnsupported(t *testing.T) {
	root := Root{Path: "/private/tmp/not-opened", Device: 1, Inode: 2}
	if out, err := InspectEmpty(context.Background(), root); err == nil || out != nil {
		t.Fatal("unsupported host accepted empty inspection", out)
	}
	if err := WithClosedEmptyInspection(context.Background(), root, func(EmptyInspection) error {
		t.Fatal("unsupported host reached visitor")
		return nil
	}); err == nil {
		t.Fatal("unsupported host accepted closed inspection")
	}
}

func TestPreservedInspectionUnsupported(t *testing.T) {
	selection, expected, _ := preservedPureFixture(t)
	root := Root{Path: "/private/tmp/not-opened", Device: 1, Inode: 2}
	if out, err := InspectPreserved(context.Background(), root, selection, expected, func(PreservedInspection) error { t.Fatal("unsupported visitor called"); return nil }); err == nil || out != nil {
		t.Fatal("unsupported platform accepted observation")
	}
}

func TestRetiredRecordsUnsupported(t *testing.T) {
	if settled, err := (Retired{Root: "/private/tmp/not-opened"}).Settled(context.Background()); settled || err == nil {
		t.Fatal("unsupported platform settled the retired records")
	}
}
