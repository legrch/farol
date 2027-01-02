// Package settings compares saved Task facts without granting authority.
package settings

import (
	"context"
	"sort"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
)

// CompareSettingsQuery holds the two saved snapshots to compare.
type CompareSettingsQuery struct {
	Before    []byte
	Candidate []byte
}

type CompareSettingsResult struct {
	Changed bool
}

// CompareSettings retains no mutable input or result. Callers must not mutate bytes
// during the call. Errors never carry a comparison result or saved contents.
func (s *Service) CompareSettings(ctx context.Context, q CompareSettingsQuery) (*CompareSettingsResult, error) {
	before, candidate := q.Before, q.Candidate
	if s == nil || s.decoder == nil || s.policy == nil || s.comparator == nil || ctx == nil || ctx.Err() != nil {
		return nil, &Failure{Code: Unavailable}
	}
	if len(before) > MaxSnapshotBytes || len(candidate) > MaxSnapshotBytes {
		return nil, &Failure{Code: Invalid}
	}
	a, err := s.decoder.Decode(append([]byte(nil), before...))
	if ctx.Err() != nil {
		return nil, &Failure{Code: Unavailable}
	}
	if err != nil {
		return nil, &Failure{Code: Invalid}
	}
	b, err := s.decoder.Decode(append([]byte(nil), candidate...))
	if ctx.Err() != nil {
		return nil, &Failure{Code: Unavailable}
	}
	if err != nil {
		return nil, &Failure{Code: Invalid}
	}
	left, err := s.project(a)
	if ctx.Err() != nil {
		return nil, &Failure{Code: Unavailable}
	}
	if err != nil {
		return nil, err
	}
	right, err := s.project(b)
	if ctx.Err() != nil {
		return nil, &Failure{Code: Unavailable}
	}
	if err != nil {
		return nil, err
	}
	equal, err := s.comparator.Equal(capabilityport.EqualParams{
		Before:    left,
		Candidate: right,
	})
	if err != nil {
		return nil, &Failure{Code: Invalid}
	}
	if ctx.Err() != nil {
		return nil, &Failure{Code: Unavailable}
	}
	return &CompareSettingsResult{Changed: !equal}, nil
}

func (s *Service) project(f clientport.TaskCurrentSettingsFacts) (capabilityport.TaskSettingsProjection, error) {
	var none capabilityport.TaskSettingsProjection
	if f.Status == "settings-invalid" {
		return capabilityport.TaskSettingsProjection{Status: f.Status}, nil
	}
	if f.Status != "parsed" {
		return none, &Failure{Code: Invalid}
	}
	identity, err := s.policy.IdentifyTaskPolicy(append([]byte(nil), f.Tasks...))
	if err != nil {
		return none, &Failure{Code: Unavailable}
	}
	switch identity.Kind {
	case capabilityport.TaskSettingsPolicyValid:
		if !digest.Valid(identity.SHA256) {
			return none, &Failure{Code: Unavailable}
		}
	case capabilityport.TaskSettingsPolicyMissing, capabilityport.TaskSettingsPolicyInvalid:
		if identity.SHA256 != "" {
			return none, &Failure{Code: Unavailable}
		}
	default:
		return none, &Failure{Code: Unavailable}
	}
	out := capabilityport.TaskSettingsProjection{
		Status:             f.Status,
		Policy:             identity,
		ComputerID:         f.Computer.ComputerID,
		ComputerGeneration: f.Computer.Generation,
		Setup:              f.Setup,
		NativeHosts: clientport.TaskCurrentNativeHosts{
			Generation: f.NativeHosts.Generation,
			Route:      f.NativeHosts.Route,
		},
		Workspaces: []source.Workspace{},
	}
	if f.NativeHosts.Host != nil {
		h := f.NativeHosts.Host
		out.NativeHosts.Host = map[string]any{
			"executablePath":    h["executablePath"],
			"executableSha256":  h["executableSha256"],
			"version":           h["version"],
			"protocol":          h["protocol"],
			"baseSchemaSha256":  h["schemaSha256"],
			"localVerification": h["localVerification"],
			"taskSource":        h["taskSource"],
		}
	}
	if f.NativeHosts.Route != nil {
		id, ok := f.NativeHosts.Route["workspaceId"].(string)
		if !ok {
			return none, &Failure{Code: Invalid}
		}
		out.SelectedWorkspaceID = &id
		for _, workspace := range f.Computer.Workspaces {
			if workspace.WorkspaceID != id {
				continue
			}
			workspace.ExcludedPaths = append([]string{}, workspace.ExcludedPaths...)
			sort.Strings(workspace.ExcludedPaths)
			out.Workspaces = append(out.Workspaces, workspace)
		}
	}
	out.Unique = len(out.Workspaces) == 1
	// Sorting by key gives a deterministic multiset order while retaining
	// duplicate facts.
	type ordered struct {
		value source.Workspace
		key   string
	}
	items := make([]ordered, len(out.Workspaces))
	for i, w := range out.Workspaces {
		key, err := s.comparator.WorkspaceKey(w)
		if err != nil {
			return none, &Failure{Code: Invalid}
		}
		items[i] = ordered{w, key}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].key < items[j].key })
	for i := range items {
		out.Workspaces[i] = items[i].value
	}
	return out, nil
}
