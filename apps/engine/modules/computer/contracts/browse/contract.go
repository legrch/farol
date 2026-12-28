// Package browse publishes independent owner Settings browsing DTOs.
package browse

import (
	"context"
	"errors"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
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
	var classified *authority.Failure
	if errors.As(err, &classified) && classified != nil && codes[classified.Code] && sources[classified.Source] {
		return &Failure{Code: classified.Code, Source: classified.Source, Retry: "never", Excluded: classified.Excluded}
	}
	return &Failure{Code: "WORKSPACE_HELPER_FAILED", Source: "native-workspace", Retry: "never"}
}

func failure(err error) error { return Refusal(err) }

var codes = map[string]bool{
	"COMPUTER_APPROVAL_INVALID": true, "COMPUTER_APPROVAL_NOT_FOUND": true,
	"COMPUTER_APPROVAL_STORE_UNAVAILABLE": true, "AUTHORITY_OWNER_MISMATCH": true,
	"COMPUTER_AUTHORITY_STORE_UNAVAILABLE": true, "COMPUTER_INVALID_REQUEST": true,
	"COMPUTER_PATH_INVALID": true, "AUTHORITY_EXPIRED": true,
	"AUTHORITY_CAPABILITY_DENIED": true, "AUTHORITY_PATH_DENIED": true,
	"AUTHORITY_COMPUTER_MISMATCH": true,
	"WORKSPACE_INVALID_REQUEST":   true, "WORKSPACE_POLICY_TOO_LARGE": true,
	"WORKSPACE_REQUEST_CANCELLED": true, "WORKSPACE_PATH_REFUSED": true,
	"WORKSPACE_ROOT_CHANGED": true, "WORKSPACE_NOT_FOUND": true,
	"WORKSPACE_RACE_DETECTED": true, "WORKSPACE_HELPER_FAILED": true,
	"WORKSPACE_FILE_TOO_LARGE": true, "WORKSPACE_NOT_TEXT": true, "WORKSPACE_NOT_A_FILE": true,
	"WORKSPACE_SEARCH_TIMEOUT": true,
}
var sources = map[string]bool{
	"computer-approval": true, "authority-store": true,
	"computer-policy":  true,
	"native-workspace": true, "contract": true,
}
