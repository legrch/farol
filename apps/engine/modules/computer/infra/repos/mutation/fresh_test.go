package mutation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/history"
)

// settledBytes is one record of a store held in memory.
type settledBytes struct {
	key string
	raw []byte
}

func qualifyFreshProcessHistory(entries []settledBytes, selection SettledSelection) (bool, error) {
	return qualifyProcessHistoryBoundedContext(context.Background(), entries, selection, len(entries))
}

// qualifyProcessHistoryBoundedContext runs the one qualifier over records held
// in memory.
func qualifyProcessHistoryBoundedContext(ctx context.Context, entries []settledBytes, selection SettledSelection, limit int) (bool, error) {
	if ctx == nil || ctx.Err() != nil {
		return false, fault.Unavailable()
	}
	if len(entries) > limit {
		return false, preservedRefusal()
	}
	q, err := history.NewHistoryQualifier(ctx, selection)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if err := add(q, entry.key, entry.raw); err != nil {
			return false, err
		}
	}
	return q.Finish()
}

// add qualifies one record on its own. Checks that need another record wait
// for finish.
func add(q *history.HistoryQualifier, key string, raw []byte) error {
	return q.Read(key, raw)()
}

func TestFreshCancelledEmptyHistoryRefuses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	selection := SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
	unknown, err := qualifyProcessHistoryBoundedContext(ctx, nil, selection, 0)
	if unknown || err == nil || err.Error() != "COMPUTER_MUTATION_STORE_UNAVAILABLE" {
		t.Fatalf("cancelled history accepted: %v %v", unknown, err)
	}
	err = legacyQualifyOutputs(ctx, nil, nil)
	if err == nil || err.Error() != "COMPUTER_MUTATION_STORE_UNAVAILABLE" {
		t.Fatalf("cancelled output validation accepted: %v", err)
	}
}

// legacyQualifyFreshProcessHistory is the qualifier exactly as it stood before
// streaming: it holds every record's bytes and qualifies them in one pass. It is
// the frozen oracle that the streaming qualifier must agree with, verdict for
// verdict and error for error, on every corpus the tests below build.
func legacyQualifyFreshProcessHistory(ctx context.Context, entries []settledBytes, selection SettledSelection, limit int) (bool, error) {
	if ctx == nil || ctx.Err() != nil {
		return false, fault.Unavailable()
	}
	if len(entries) > limit || !mutation.Identifier(selection.OwnerID, 160) || !mutation.Identifier(selection.ProfileID, 160) || !mutation.Identifier(selection.ComputerID, 160) {
		return false, preservedRefusal()
	}
	unknownWrite := false
	parents := map[string]mutation.Identity{}
	seen := map[string]bool{}
	expected := make([]legacyExpectedRecord, len(entries))
	for n, entry := range entries {
		if ctx.Err() != nil {
			return false, fault.Unavailable()
		}
		if seen[entry.key] {
			return false, preservedRefusal()
		}
		seen[entry.key] = true
		var header struct {
			Version uint8           `json:"schemaVersion"`
			Kind    string          `json:"kind"`
			Record  json.RawMessage `json:"record"`
		}
		if document.DecodeStrict(entry.raw, &header) != nil {
			return false, preservedRefusal()
		}
		expected[n] = legacyExpectedRecord{Key: entry.key}
		var identity mutation.Identity
		var retiredKey string
		switch {
		case header.Version == 2 && header.Kind == "workspace_owner_mutation", header.Version == 3 && header.Kind == "workspace_connector_mutation":
			state, err := document.Decode(entry.raw)
			if err != nil {
				return false, preservedRefusal()
			}
			identity = state.Binding().Identity
		case document.Retired(header.Version, header.Kind):
			var err error
			identity, retiredKey, _, err = document.DecodeRetired(entry.raw)
			if err != nil {
				return false, preservedRefusal()
			}
		case header.Version == 4 && header.Kind == "workspace_connector_process":
			scope, intent, err := document.DecodeProcess(entry.raw)
			if err != nil {
				return false, preservedRefusal()
			}
			identity = document.ProcessIdentity(scope, intent.OperationID)
			if intent.Seal.Write {
				unknownWrite = true
			}
		case (header.Version == 5 || header.Version == 6) && header.Kind == "workspace_connector_process_terminal":
			result, _, err := document.DecodeProcessTerminal(entry.raw)
			if err != nil || result == nil {
				return false, preservedRefusal()
			}
			identity = document.ProcessIdentity(result.Scope, result.Intent.OperationID)
			parents[entry.key] = identity
			if result.Intent.Seal.Write && !processTerminalGroupConfirmed(result) {
				unknownWrite = true
			}
		case header.Version == 5 && header.Kind == "workspace_connector_process_output":
			// The existing terminal/output validator below binds every chunk to
			// its complete parent result, digest and original identity.
			continue
		default:
			return false, preservedRefusal()
		}
		key, err := document.RecordKey(identity)
		if retiredKey != "" {
			key = retiredKey
		}
		if err != nil || key != entry.key || identity.OwnerID != selection.OwnerID || identity.ProfileID != selection.ProfileID || identity.ComputerID != selection.ComputerID {
			return false, preservedRefusal()
		}
		expected[n].Identity = identity
	}
	for n, entry := range entries {
		if ctx.Err() != nil {
			return false, fault.Unavailable()
		}
		if expected[n].Identity.OwnerID != "" {
			continue
		}
		var envelope document.ProcessOutputEnvelope
		if document.DecodeStrict(entry.raw, &envelope) != nil {
			return false, preservedRefusal()
		}
		identity, ok := parents[envelope.Record.Parent]
		if !ok {
			return false, preservedRefusal()
		}
		expected[n].Identity, expected[n].OutputParent = identity, envelope.Record.Parent
	}
	if err := legacyQualifyOutputs(ctx, entries, expected); err != nil {
		if ctx.Err() != nil {
			return false, fault.Unavailable()
		}
		return false, preservedRefusal()
	}
	if ctx.Err() != nil {
		return false, fault.Unavailable()
	}
	if unknownWrite {
		return true, nil
	}
	return false, nil
}

// A nil repository cannot be inspected, so only a start that must not inspect
// succeeds over it.
func TestFreshHistoryInspectsOnlyForAFreshStart(t *testing.T) {
	selection := SettledSelection{
		OwnerID:    "owner",
		ProfileID:  "profile",
		ComputerID: "computer",
	}
	var absent *Repo
	if unknown, err := absent.FreshHistory(context.Background(), false, selection); unknown || err != nil {
		t.Fatal("a start that is not fresh inspected history", unknown, err)
	}
	unknown, err := absent.FreshHistory(context.Background(), true, selection)
	var failure *fault.Failure
	if unknown || !errors.As(err, &failure) || !strings.HasPrefix(err.Error(), "FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED\n") {
		t.Fatal("unreadable history did not refuse the fresh start", unknown, err)
	}
}

// legacyExpectedRecord is the input of the independent startup oracle.
type legacyExpectedRecord struct {
	Key string
	// OutputParent binds a chunk to an independently selected process result.
	OutputParent string `json:",omitempty"`
	Identity     mutation.Identity
}

func legacyQualifyOutputs(ctx context.Context, entries []settledBytes, expected []legacyExpectedRecord) error {
	if ctx == nil || ctx.Err() != nil {
		return fault.Unavailable()
	}
	named := make(map[string]string)
	selected := make(map[string]legacyExpectedRecord, len(expected))
	byKey := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		if ctx.Err() != nil {
			return fault.Unavailable()
		}
		if _, exists := byKey[entry.key]; exists {
			return preservedRefusal()
		}
		byKey[entry.key] = entry.raw
	}
	for _, e := range expected {
		if ctx.Err() != nil {
			return fault.Unavailable()
		}
		selected[e.Key] = e
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return fault.Unavailable()
		}
		var header struct {
			Version uint8           `json:"schemaVersion"`
			Kind    string          `json:"kind"`
			Record  json.RawMessage `json:"record"`
		}
		if document.DecodeStrict(entry.raw, &header) != nil {
			return preservedRefusal()
		}
		if (header.Version != 6 && header.Version != 5) || header.Kind != "workspace_connector_process_terminal" {
			continue
		}
		_, terminal, err := document.DecodeProcessTerminal(entry.raw)
		if err != nil {
			return preservedRefusal()
		}
		for _, stream := range []struct {
			name   string
			chunks []document.ProcessOutputDigest
		}{{"stdout", terminal.Record.Stdout}, {"stderr", terminal.Record.Stderr}} {
			for _, chunk := range stream.chunks {
				if ctx.Err() != nil {
					return fault.Unavailable()
				}
				key := document.ProcessOutputKey(entry.key, stream.name, chunk)
				e, ok := selected[key]
				if !ok || e.OutputParent != entry.key || e.Identity != selected[entry.key].Identity || named[key] != "" {
					return preservedRefusal()
				}
				named[key] = entry.key
				if _, err := document.DecodeProcessOutput(byKey[key], entry.key, stream.name, chunk); err != nil {
					return preservedRefusal()
				}
			}
		}
	}
	for _, e := range expected {
		if ctx.Err() != nil {
			return fault.Unavailable()
		}
		if e.OutputParent != "" && named[e.Key] != e.OutputParent {
			return preservedRefusal()
		}
	}
	return nil
}

// preservedRefusal is the refusal of a history that does not qualify.
func preservedRefusal() error {
	return fault.NewFailure("COMPUTER_MUTATION_STORE_NOT_PRESERVED")
}

// processTerminalGroupConfirmed is the owned-group witness as the one-pass
// original read it.
func processTerminalGroupConfirmed(result *process.Completion) bool {
	return result != nil && result.Observation.GroupCleanup == process.CleanupConfirmed
}
