// Package browse publishes independent owner Settings browsing DTOs.
package browse

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
)

// browser is what this contract asks of the browsing service.
type browser interface {
	Inspect(context.Context, app.InspectQuery) (*app.InspectResult, error)
	List(context.Context, app.ListQuery) (*app.ListResult, error)
	Search(context.Context, app.SearchQuery) (*app.SearchResult, error)
	Snapshot(context.Context, app.SnapshotQuery) (*app.SnapshotResult, error)
}

type Contract struct{ service browser }

func New(service browser) *Contract {
	// A nil service must stay absent so that every operation refuses it.
	if service == (*app.Service)(nil) {
		return &Contract{}
	}
	return &Contract{service: service}
}

type Root struct{ Path, Device, Inode string }

// Failure is a refusal. Excluded says that an exclusion refuses the path.
type Failure struct {
	Code, Source, Retry string
	Excluded            bool
}

func (f *Failure) Error() string { return f.Code + " (" + f.Source + ")" }

// Refusal is the boundary form of an error a consumer took from the browsing
// application service itself: only allowlisted codes and sources cross.
func Refusal(err error) *Failure {
	code, source, excluded := app.Disclosed(err)
	return &Failure{Code: code, Source: source, Retry: "never", Excluded: excluded}
}

func failure(err error) error { return Refusal(err) }
