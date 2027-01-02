package workspace

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type ListWorkspacesQuery struct {
	Expected authority.Binding
}

type ListWorkspacesResult struct {
	Workspaces  []CatalogueEntry
	Consistency string
	Next        string
}

// ListWorkspaces obtains candidates only from the selected participant's sealed
// subtree scopes. Each native context is checked in two complete ordered passes.
// A workspace whose folder the native boundary refuses (policy, ownership,
// missing, unreadable) is reported on its own entry and no longer hides the
// usable ones; any other failure still discards the whole collection.
func (service *Service) ListWorkspaces(ctx context.Context, q ListWorkspacesQuery) (*ListWorkspacesResult, error) {
	route, err := service.current(ctx)
	if err != nil {
		return nil, err
	}
	access, err := route.SelectCatalogue(ctx, q.Expected)
	s, err := service.bind(route, access, err)
	if err != nil {
		return nil, err
	}
	if err := present(ctx); err != nil {
		return nil, err
	}
	return s.catalogue(ctx)
}

func (s leased) catalogue(ctx context.Context) (*ListWorkspacesResult, error) {
	seal, err := s.captureDiscovery(ctx)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	seen := map[string]bool{}
	for _, scope := range seal.participant.Grant.Workspaces {
		if scope.Mode != authority.Subtree {
			continue
		}
		id := scope.WorkspaceID
		if !mutation.Identifier(id, 120) || seen[id] {
			return nil, contractInvalid("COMPUTER_WORKSPACE_CATALOGUE_INVALID")
		}
		ids = append(ids, id)
		seen[id] = true
		if len(ids) > 32 {
			return nil, contractInvalid("COMPUTER_WORKSPACE_CATALOGUE_INVALID")
		}
	}
	entries := make([]CatalogueEntry, 0, len(ids))
	for pass := 0; pass < 2; pass++ {
		for index, id := range ids {
			var entry CatalogueEntry
			out, err := s.directoryContext(ctx, id, ".", true)
			if err != nil {
				refused, ok := refusedEntry(seal, id, err)
				if !ok {
					return nil, err
				}
				entry = refused
			} else {
				if !out.valid(".") {
					return nil, contractInvalid("COMPUTER_CONTRACT_INVALID")
				}
				entry = CatalogueEntry{
					WorkspaceID:      id,
					Root:             out.Root,
					ApprovedRoot:     out.ApprovedRoot,
					WritableByOthers: out.WritableByOthers,
				}
			}
			if pass == 0 {
				entries = append(entries, entry)
			} else if entries[index] != entry {
				return nil, contractInvalid("COMPUTER_WORKSPACE_CONTEXT_CHANGED")
			}
		}
	}
	var response *ListWorkspacesResult
	err = s.discloseDiscovery(ctx, seal, func() {
		response = &ListWorkspacesResult{Workspaces: entries,
			Consistency: "twice-checked current authority and physical roots; not an atomic filesystem snapshot",
			Next:        "Use the exact workspaceId with computer_workspace_bootstrap before working in that folder. Folder names and paths are not workspace IDs."}
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

// CatalogueRefusal is the allowlisted, path-free reason one workspace could not
// be inspected. The zero value means the workspace was usable.
type CatalogueRefusal struct {
	Code   string
	Source string
	Stage  string
	Reason string
}

// Refused reports whether the entry carries a refusal instead of a verified root.
func (r CatalogueRefusal) Refused() bool {
	return r.Code != ""
}

// CatalogueEntry is comparable so the two passes can be checked for equality.
// A refused entry carries only the workspace ID and its refusal: no root was
// verified, so none is published.
// WritableByOthers is meaningful only for a verified entry.
type CatalogueEntry struct {
	WorkspaceID      string
	Root             string
	ApprovedRoot     workspace.Root
	WritableByOthers bool
	Refusal          CatalogueRefusal
}

// refusedEntry maps a per-workspace native refusal to its entry. Only refusals
// about this one folder qualify; authority, contract, cancellation, race and
// helper failures keep failing the whole call. The grant and approval sealed at
// the start supply the root, and the entry is dropped to the original error when
// they do not form a well-formed context.
func refusedEntry(seal discoverySeal, id string, err error) (CatalogueEntry, bool) {
	var failure *domain.AuthorityFailure
	if !errors.As(err, &failure) || failure == nil || failure.Source != "native-workspace" {
		return CatalogueEntry{}, false
	}
	if failure.Code != "WORKSPACE_PATH_REFUSED" && failure.Code != "WORKSPACE_NOT_FOUND" {
		return CatalogueEntry{}, false
	}
	if _, found := authority.FindScope(seal.participant.Grant, id); !found {
		return CatalogueEntry{}, false
	}
	if _, found := authority.FindApproved(seal.approval, id); !found {
		return CatalogueEntry{}, false
	}
	refusal := CatalogueRefusal{
		Code:   failure.Code,
		Source: failure.Source,
	}
	if failure.Code == "WORKSPACE_PATH_REFUSED" && authority.SafeWorkspaceReadDiagnostic(failure.Stage, failure.Reason) {
		refusal.Stage, refusal.Reason = failure.Stage, failure.Reason
	}
	return CatalogueEntry{
		WorkspaceID: id,
		Refusal:     refusal,
	}, true
}
