package search

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/publisher"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

type reader struct {
	asked  []selection.Read
	answer func(selection.Read) selection.Answer
}

func (r *reader) Read(_ context.Context, read selection.Read) selection.Answer {
	r.asked = append(r.asked, read)
	return r.answer(read)
}

func TestSearchAsksOnceAndCarriesTheRefusal(t *testing.T) {
	limited := &reader{answer: func(selection.Read) selection.Answer {
		return selection.Answer{Refusal: selection.RateLimited, RetryAt: 7}
	}}
	for _, own := range []bool{false, true} {
		limited.asked = nil
		result, err := New(limited, publisher.Pin{}).Search(context.Background(), SearchQuery{
			Installed: selection.Installed{Version: "0.5.0", BuildVersion: "5"}, Channel: selection.Stable, Own: own,
		})
		if err != nil || result.Refusal != selection.RateLimited || result.RetryAt != 7 || len(limited.asked) != 1 {
			t.Fatalf("own %v: %+v %v after %d requests", own, result, err, len(limited.asked))
		}
	}
}

func TestSearchTellsNoUpdateFromNoRelease(t *testing.T) {
	empty := &reader{answer: func(read selection.Read) selection.Answer {
		return selection.Answer{Body: []byte("[]"), FinalURL: read.URL}
	}}
	query := SearchQuery{Installed: selection.Installed{Version: "0.5.0", BuildVersion: "5"}, Channel: selection.Stable}
	if result, _ := New(empty, publisher.Pin{}).Search(context.Background(), query); result.Refusal != "" || result.Candidate != nil {
		t.Fatalf("newer = %+v", result)
	}
	query.Own = true
	if result, _ := New(empty, publisher.Pin{}).Search(context.Background(), query); result.Refusal != selection.ReleaseNotFound {
		t.Fatalf("own = %+v", result)
	}
}

func TestSearchAsksForNothingWithoutAnInstalledVersion(t *testing.T) {
	none := &reader{}
	if result, _ := New(none, publisher.Pin{}).Search(context.Background(), SearchQuery{Channel: selection.Stable}); result.Refusal != selection.InstalledInvalid || len(none.asked) != 0 {
		t.Fatalf("result = %+v after %d requests", result, len(none.asked))
	}
}
