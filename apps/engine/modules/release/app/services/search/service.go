// Package search finds the update, or the published manifest of the installed
// release, on GitHub. What is asked and what an answer means belong to
// domain/selection; how it is asked belongs to the reader.
package search

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// Service searches the releases.
type Service struct{ reader client.ReleaseReader }

// New composes the service.
func New(reader client.ReleaseReader) *Service { return &Service{reader: reader} }

// SearchQuery names the installed build and the channel it follows. Own asks for
// the installed release itself instead of a later one.
type SearchQuery struct {
	Installed selection.Installed
	Channel   selection.Channel
	Own       bool
}

// SearchResult is the end of the search, a refusal included.
type SearchResult struct{ selection.Result }

// Search asks for one document after another, each once, until there is a result.
func (s *Service) Search(ctx context.Context, query SearchQuery) (*SearchResult, error) {
	search := selection.Newer(query.Installed, query.Channel)
	if query.Own {
		search = selection.Own(query.Installed, query.Channel)
	}
	for read, open := search.Next(); open; read, open = search.Next() {
		search.Take(s.reader.Read(ctx, read))
	}
	result, _ := search.Result()
	return &SearchResult{result}, nil
}
