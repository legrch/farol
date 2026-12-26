// Package search finds the update, or the published manifest of the installed
// release, on GitHub. What is asked and what an answer means belong to
// domain/selection; how it is asked belongs to the reader.
package search

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/publisher"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// Service searches the releases.
type Service struct {
	reader client.ReleaseReader
	pin    publisher.Pin
}

// New composes the service. pin is the publisher of this build.
func New(reader client.ReleaseReader, pin publisher.Pin) *Service {
	return &Service{reader: reader, pin: pin}
}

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
	search := selection.Newer(query.Installed, query.Channel, s.pin)
	if query.Own {
		search = selection.Own(query.Installed, query.Channel, s.pin)
	}
	for read, open := search.Next(); open; read, open = search.Next() {
		search.Take(s.reader.Read(ctx, read))
	}
	result, _ := search.Result()
	return &SearchResult{result}, nil
}

// Searches is the search as the owner of an update asks for it.
type Searches struct{ Service *Service }

var _ capability.DeliverySearch = Searches{}

// Newer searches for the release that updates the installed one.
func (s Searches) Newer(ctx context.Context, installed selection.Installed, channel selection.Channel) selection.Result {
	// Search has no error of its own: a refusal is a result.
	found, _ := s.Service.Search(ctx, SearchQuery{Installed: installed, Channel: channel})
	return found.Result
}
