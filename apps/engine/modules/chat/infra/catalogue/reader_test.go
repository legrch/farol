package catalogue_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/catalogue"
)

func TestReaderPaginationIsBoundedAndDetached(t *testing.T) {
	s := scope(selection.CodexTask)
	stamp := catalogue.Stamp{Epoch: 1, Revision: "fixture", ObservedAtMillis: 10, ExpiresAtMillis: 100}
	tr := &transport{}
	for i := 0; i < 20; i++ {
		tr.pages = append(tr.pages, catalogue.Page{Scope: s, Body: []byte(fmt.Sprintf(`{"data":[],"nextCursor":"page-%d"}`, i))})
	}
	if out, err := catalogue.Read(context.Background(), tr, s, selection.AppServer, stamp); err != catalogue.Invalid || out.Complete || tr.calls != 20 {
		t.Fatalf("unbounded/partial read: %+v %v calls=%d", out, err, tr.calls)
	}
	first := strings.Replace(appJSON, `"nextCursor":null`, `"nextCursor":"next"`, 1)
	second := strings.Replace(appJSON, `"fixture-model"`, `"different-model"`, 1)
	tr = &transport{pages: []catalogue.Page{{Scope: s, Body: []byte(first)}, {Scope: s, Body: []byte(second)}}}
	if _, err := catalogue.Read(context.Background(), tr, s, selection.AppServer, stamp); err != catalogue.Invalid {
		t.Fatal("duplicate UI ID across pages escaped")
	}
	body := []byte(appJSON)
	tr = &transport{pages: []catalogue.Page{{Scope: s, Body: body}}}
	out, err := catalogue.Read(context.Background(), tr, s, selection.AppServer, stamp)
	if err != nil {
		t.Fatal(err)
	}
	for i := range body {
		body[i] = 'x'
	}
	if out.Entries[0].Slug != "fixture-model" || out.Entries[0].Efforts[0] != "deliberate" {
		t.Fatal("reader retained transport bytes")
	}
}

func TestReaderNeverPublishesPartialOrForeignList(t *testing.T) {
	s := scope(selection.CodexTask)
	source := selection.AppServer
	stamp := catalogue.Stamp{Epoch: 1, Revision: "fixture", ObservedAtMillis: 10, ExpiresAtMillis: 100}
	page := strings.Replace(appJSON, `"nextCursor":null`, `"nextCursor":"page-2"`, 1)
	foreign := s
	foreign.AccountID = "fixture-account-B"
	for name, f := range map[string]*transport{
		"partial":                {pages: []catalogue.Page{{Scope: s, Body: []byte(page)}}},
		"duplicate across pages": {pages: []catalogue.Page{{Scope: s, Body: []byte(page)}, {Scope: s, Body: []byte(appJSON)}}},
		"foreign account":        {pages: []catalogue.Page{{Scope: foreign, Body: []byte(appJSON)}}},
		"missing network":        {err: errors.New("do not expose private provider error")},
		"repeating cursor":       {pages: []catalogue.Page{{Scope: s, Body: []byte(`{"data":[],"nextCursor":"page-2"}`)}, {Scope: s, Body: []byte(`{"data":[],"nextCursor":"page-2"}`)}}},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := catalogue.Read(context.Background(), f, s, source, stamp)
			if err == nil || out.Complete || len(out.Entries) != 0 || strings.Contains(err.Error(), "private") {
				t.Fatalf("partial/raw error escaped: %+v %v", out, err)
			}
		})
	}
	f := &transport{pages: []catalogue.Page{{Scope: s, Body: []byte(appJSON)}}}
	invalid := s
	invalid.AccountID = ""
	if _, err := catalogue.Read(context.Background(), f, invalid, source, stamp); err == nil || f.calls != 0 {
		t.Fatal("invalid identity disclosed to transport")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := catalogue.Read(ctx, f, s, source, stamp); err == nil || f.calls != 0 {
		t.Fatal("cancelled request contacted transport")
	}
	ctx, cancel = context.WithCancel(context.Background())
	f.cancel = cancel
	if out, err := catalogue.Read(ctx, f, s, source, stamp); err == nil || out.Complete {
		t.Fatal("cancelled final list published complete snapshot")
	}
}
