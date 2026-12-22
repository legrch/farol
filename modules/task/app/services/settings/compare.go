// Package settings compares saved Task facts without granting authority.
package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"

	"github.com/legrch/farol/modules/task/app/ports/capability"
	"github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/pkg/kernel/domain/digest"
)

const MaxSnapshotBytes = 1 << 20
const Invalid = "TASK_CURRENT_SETTINGS_INVALID"
const Unavailable = "TASK_CURRENT_SETTINGS_UNAVAILABLE"

type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

type Service struct {
	decoder client.TaskCurrentSettingsDecoder
	policy  capability.TaskSettingsPolicyIdentityResolver
}

func New(decoder client.TaskCurrentSettingsDecoder, policy capability.TaskSettingsPolicyIdentityResolver) *Service {
	return &Service{decoder: decoder, policy: policy}
}

// CompareQuery holds the two saved snapshots to compare.
type CompareQuery struct{ Before, Candidate []byte }

type CompareResult struct{ Changed bool }

// Compare retains no mutable input or result. Callers must not mutate bytes
// during the call. Errors never carry a comparison result or saved contents.
func (s *Service) Compare(ctx context.Context, query CompareQuery) (*CompareResult, error) {
	before, candidate := query.Before, query.Candidate
	if s == nil || s.decoder == nil || s.policy == nil || ctx == nil || ctx.Err() != nil {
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
	leftJSON, err := json.Marshal(left)
	if err != nil {
		return nil, &Failure{Code: Invalid}
	}
	rightJSON, err := json.Marshal(right)
	if err != nil {
		return nil, &Failure{Code: Invalid}
	}
	changed := !bytes.Equal(leftJSON, rightJSON)
	if ctx.Err() != nil {
		return nil, &Failure{Code: Unavailable}
	}
	return &CompareResult{Changed: changed}, nil
}

type projection struct {
	Status                         string
	Policy                         capability.TaskSettingsPolicyIdentity
	NativeHosts                    client.TaskCurrentNativeHosts
	ComputerID, ComputerGeneration string
	SelectedWorkspaceID            *string
	Unique                         bool
	Workspaces                     []client.TaskCurrentWorkspace
	Setup                          client.TaskCurrentSetup
}

func (s *Service) project(f client.TaskCurrentSettingsFacts) (projection, error) {
	if f.Status == "settings-invalid" {
		return projection{Status: f.Status}, nil
	}
	if f.Status != "parsed" {
		return projection{}, &Failure{Code: Invalid}
	}
	identity, err := s.policy.IdentifyTaskPolicy(append([]byte(nil), f.Tasks...))
	if err != nil {
		return projection{}, &Failure{Code: Unavailable}
	}
	switch identity.Kind {
	case capability.TaskSettingsPolicyValid:
		if !digest.Valid(identity.SHA256) {
			return projection{}, &Failure{Code: Unavailable}
		}
	case capability.TaskSettingsPolicyMissing, capability.TaskSettingsPolicyInvalid:
		if identity.SHA256 != "" {
			return projection{}, &Failure{Code: Unavailable}
		}
	default:
		return projection{}, &Failure{Code: Unavailable}
	}
	out := projection{Status: f.Status, Policy: identity, ComputerID: f.Computer.ComputerID,
		ComputerGeneration: f.Computer.Generation, Setup: f.Setup,
		NativeHosts: client.TaskCurrentNativeHosts{Generation: f.NativeHosts.Generation, Route: f.NativeHosts.Route},
		Workspaces:  []client.TaskCurrentWorkspace{}}
	if f.NativeHosts.Host != nil {
		h := f.NativeHosts.Host
		out.NativeHosts.Host = map[string]any{"executablePath": h["executablePath"],
			"executableSha256": h["executableSha256"], "version": h["version"], "protocol": h["protocol"],
			"baseSchemaSha256": h["schemaSha256"], "localVerification": h["localVerification"], "taskSource": h["taskSource"]}
	}
	if f.NativeHosts.Route != nil {
		id, ok := f.NativeHosts.Route["workspaceId"].(string)
		if !ok {
			return projection{}, &Failure{Code: Invalid}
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
	// All workspace values have bounded, JSON-compatible types. Sorting encoded
	// values gives a deterministic multiset order while retaining duplicate facts.
	type ordered struct {
		value client.TaskCurrentWorkspace
		key   string
	}
	items := make([]ordered, len(out.Workspaces))
	for i, w := range out.Workspaces {
		key, err := json.Marshal(w)
		if err != nil {
			return projection{}, &Failure{Code: Invalid}
		}
		items[i] = ordered{w, string(key)}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].key < items[j].key })
	for i := range items {
		out.Workspaces[i] = items[i].value
	}
	return out, nil
}
