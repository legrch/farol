package result

import (
	"context"
	"errors"
	"testing"
)

func TestDurableResultPublicationFailureStaysStickyAndFenceOneShot(t *testing.T) {
	for _, failure := range []string{"append", "readback", "corrupt", "late-request", "late-lifetime", "late-inventory"} {
		t.Run(failure, func(t *testing.T) {
			n, s, cancelLife := durableFixture(t, TextLimits())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch failure {
			case "append":
				s.appendErr = Unknown
			case "readback":
				s.afterAppend = func() { s.readErr = Unknown }
			case "corrupt":
				s.afterAppend = func() { s.corruptRead = true }
			case "late-request":
				s.afterAppend = cancel
			case "late-lifetime":
				s.afterAppend = cancelLife
			case "late-inventory":
				s.afterAppend = func() { s.inventoryErr = Unknown }
			}
			if r, err := n.RetainResult(ctx, requestFixture()); r != nil || !errors.Is(err, Unknown) {
				t.Fatal("uncertain publication returned receipt", err)
			}
			if !n.poisoned || s.poisonCalls != 1 {
				t.Fatal("uncertainty not sticky")
			}
			if _, err := n.RetainResult(context.Background(), requestFixture()); !errors.Is(err, Unknown) {
				t.Fatal("uncertainty retry accepted", err)
			}
			if err := n.FenceResults(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := n.FenceResults(context.Background()); err != nil || s.poisonCalls != 1 || s.appendCalls != 1 {
				t.Fatal("fence/publication retried", err)
			}
		})
	}
	n, s, _ := durableFixture(t, TextLimits())
	r, err := n.RetainResult(context.Background(), requestFixture())
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := n.FenceResults(cancelled); err != nil {
		t.Fatal("cancelled fence did not attempt", err)
	}
	if _, err := n.ReadResult(context.Background(), resultReadFixture(r)); !errors.Is(err, Unknown) {
		t.Fatal("known commit escaped late outcome fence", err)
	}
	if _, err := newResultOwner(context.Background(), context.Background(), n.root, n.scope, n.limits, s); !errors.Is(err, Unknown) {
		t.Fatal("marker did not fence reload", err)
	}
}

func TestDurableResultMalformedLoadedBytesMissingAndChangedKnownRecordFence(t *testing.T) {
	for _, kind := range []string{"malformed", "profile", "root", "child", "key", "removed", "changed"} {
		t.Run(kind, func(t *testing.T) {
			n, s, _ := durableFixture(t, TextLimits())
			q := requestFixture()
			r, err := n.RetainResult(context.Background(), q)
			if err != nil {
				t.Fatal(err)
			}
			key := resultKey(q)
			raw := s.files[key]
			record, _ := decodeResult(raw)
			switch kind {
			case "malformed":
				s.files[key] = []byte("{}")
			case "profile":
				record.Request.Binding.ProfileID = "other"
				s.files[key], _ = encodeResult(record)
			case "root":
				record.Root.Inode++
				s.files[key], _ = encodeResult(record)
			case "child":
				record.StorageRoot.Inode++
				s.files[key], _ = encodeResult(record)
			case "key":
				delete(s.files, key)
				s.files["wrong"] = raw
			case "removed":
				delete(s.files, key)
			case "changed":
				record.Request.Payload = []byte("changed")
				s.files[key], _ = encodeResult(record)
			}
			if _, err := n.ReadResult(context.Background(), resultReadFixture(r)); !errors.Is(err, Unknown) || s.poisonCalls != 1 {
				t.Fatal("bad inventory returned bytes", err)
			}
		})
	}
}
