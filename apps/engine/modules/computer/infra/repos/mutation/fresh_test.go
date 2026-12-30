package mutation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestFreshCancelledEmptyHistoryRefuses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	unknown, err := qualifyProcessHistoryBoundedContext(ctx, nil, selection, 0)
	if unknown || err == nil || err.Error() != "COMPUTER_MUTATION_STORE_UNAVAILABLE" {
		t.Fatalf("cancelled history accepted: %v %v", unknown, err)
	}
	err = legacyQualifyOutputs(ctx, nil, nil)
	if err == nil || err.Error() != "COMPUTER_MUTATION_STORE_UNAVAILABLE" {
		t.Fatalf("cancelled output validation accepted: %v", err)
	}
}

func TestFreshHistoryCancelledQualificationRefuses(t *testing.T) {
	selection, entries := freshHistoryBoundaryFixtureForCancellation(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := qualifyProcessHistoryBoundedContext(ctx, entries, selection, len(entries)); err == nil {
		t.Fatal("cancelled qualification was accepted")
	}
}

func freshHistoryBoundaryFixtureForCancellation(t *testing.T) (SettledSelection, []settledBytes) {
	t.Helper()
	_, _, scope, intent := processFixture()
	raw, err := encodeProcess(scope, intent)
	if err != nil {
		t.Fatal(err)
	}
	key, err := recordKey(processIdentity(scope, intent.OperationID))
	if err != nil {
		t.Fatal(err)
	}
	return SettledSelection{OwnerID: scope.OwnerID, ProfileID: scope.Host.ProfileID, ComputerID: scope.ComputerID}, []settledBytes{{key: key, raw: raw}}
}

func TestFreshHistoryPreservesMarkerAndChecksSettledParent(t *testing.T) {
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	b := domain.SelfTestBinding{Identity: domain.Identity{Scope: domain.ScopeOwnerSettings, OperationID: scratchTestRun, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 7, Version: 2}
	key, _ := selfTestMarkerKey(b)
	for _, phase := range []domain.SelfTestMarkerPhase{domain.SelfTestMarkerSelected, domain.SelfTestMarkerSettling, domain.SelfTestMarkerSettled} {
		marker, _ := domain.RestoreSelfTestMarker(b, phase)
		raw, err := encodeSelfTestMarker(marker)
		if err != nil {
			t.Fatal(err)
		}
		entries := []settledBytes{{key: key, raw: raw}}
		_, err = qualifyFreshProcessHistory(entries, selection)
		if (phase != domain.SelfTestMarkerSelected) != (err != nil) {
			t.Fatal("invalid marker qualification", phase, err)
		}
		if phase == domain.SelfTestMarkerSelected {
			ok, err := qualifyStagingHistory(entries, selection)
			if err != nil || ok {
				t.Fatal("unsettled marker granted staging", phase, err)
			}
			continue
		}
		parent, err := domain.RestoreSelfTest(b, domain.Failed, &domain.SelfTestResult{Status: "failed", Steps: []domain.SelfTestStep{{Name: "scratch", Status: "fail", Operation: scratchTestRun}}})
		if err != nil {
			t.Fatal(err)
		}
		parentRaw, _ := encodeSelfTest(parent)
		parentKey, _ := selfTestKey(b.Identity)
		entries = append(entries, settledBytes{key: parentKey, raw: parentRaw})
		if _, err := qualifyFreshProcessHistory(entries, selection); err != nil {
			t.Fatal("valid marker rejected", err)
		}
		if ok, err := qualifyStagingHistory(entries, selection); err != nil || ok != (phase == domain.SelfTestMarkerSettled) {
			t.Fatal("settled marker rejected", err)
		}
	}
}

func TestFreshHistoryRejectsSelectedMarkerBoundToDifferentParent(t *testing.T) {
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	b := domain.SelfTestBinding{Identity: domain.Identity{Scope: domain.ScopeOwnerSettings, OperationID: scratchTestRun, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 7, Version: 2}
	marker, _ := domain.RestoreSelfTestMarker(b, domain.SelfTestMarkerSelected)
	markerRaw, _ := encodeSelfTestMarker(marker)
	markerKey, _ := selfTestMarkerKey(b)
	b.WorkspaceID = "other"
	parent, _ := domain.RestoreSelfTest(b, domain.Prepared, nil)
	parentRaw, _ := encodeSelfTest(parent)
	parentKey, _ := selfTestKey(b.Identity)
	if _, err := qualifyFreshProcessHistory([]settledBytes{{key: markerKey, raw: markerRaw}, {key: parentKey, raw: parentRaw}}, selection); err == nil {
		t.Fatal("crossed binding accepted")
	}
}

func TestStagingHistoryAcceptsSelectedMarkerOnlyWithExactKnownTerminal(t *testing.T) {
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	b := domain.SelfTestBinding{Identity: domain.Identity{Scope: domain.ScopeOwnerSettings, OperationID: scratchTestRun, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", ComputerGeneration: 7, Version: 2}
	marker, _ := domain.RestoreSelfTestMarker(b, domain.SelfTestMarkerSelected)
	markerRaw, _ := encodeSelfTestMarker(marker)
	markerKey, _ := selfTestMarkerKey(b)
	for _, phase := range []domain.Phase{domain.Prepared, domain.OutcomeUnknown, domain.Failed} {
		var result *domain.SelfTestResult
		if phase == domain.OutcomeUnknown {
			result = &domain.SelfTestResult{Status: "unknown"}
		}
		if phase == domain.Failed {
			result = &domain.SelfTestResult{Status: "failed", Steps: []domain.SelfTestStep{{Name: "scratch", Status: "fail", Operation: scratchTestRun}}}
		}
		parent, err := domain.RestoreSelfTest(b, phase, result)
		if err != nil {
			t.Fatal(err)
		}
		parentRaw, _ := encodeSelfTest(parent)
		parentKey, _ := selfTestKey(b.Identity)
		allowed, err := qualifyStagingHistory([]settledBytes{{key: markerKey, raw: markerRaw}, {key: parentKey, raw: parentRaw}}, selection)
		if err != nil || allowed != (phase == domain.Failed) {
			t.Fatal("incorrect marker qualification", phase, allowed, err)
		}
	}
}

func TestFreshProcessHistorySeparatesReservationExitAndCleanup(t *testing.T) {
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	for _, kind := range []string{"read-reservation", "write-reservation", "clean-terminal", "group-only-terminal", "unconfirmed-terminal", "read-unconfirmed-terminal"} {
		t.Run(kind, func(t *testing.T) {
			value := terminalValue([]byte("retained output"), nil)
			value.Intent.Seal.Write = kind != "read-reservation" && kind != "read-unconfirmed-terminal"
			key, _ := recordKey(processIdentity(value.Scope, value.Intent.OperationID))
			var raw []byte
			var chunks []processOutputPublication
			var err error
			if kind == "read-reservation" || kind == "write-reservation" {
				raw, err = encodeProcess(value.Scope, value.Intent)
			} else {
				if kind == "group-only-terminal" {
					value.Observation.Supervisor = processdomain.SupervisorExited
					value.Observation.DescendantCleanup = processdomain.CleanupUnverified
				}
				if kind == "unconfirmed-terminal" || kind == "read-unconfirmed-terminal" {
					value.Observation.Supervisor = processdomain.SupervisorExited
					value.Observation.GroupCleanup, value.Observation.DescendantCleanup = processdomain.CleanupUnverified, processdomain.CleanupUnverified
				}
				raw, chunks, err = encodeProcessTerminal(value)
			}
			if err != nil {
				t.Fatal(err)
			}
			entries := []settledBytes{{key, bytes.Clone(raw)}}
			for _, chunk := range chunks {
				entries = append(entries, settledBytes{chunk.key, bytes.Clone(chunk.raw)})
			}
			unknown, err := qualifyFreshProcessHistory(entries, selection)
			wantUnknown := kind == "write-reservation" || kind == "unconfirmed-terminal"
			if err != nil || unknown != wantUnknown {
				t.Fatal("historical uncertainty blocked fresh work or was promoted to cleanup", unknown, err)
			}
			if !bytes.Equal(entries[0].raw, raw) {
				t.Fatal("retained operation was changed")
			}
			if len(chunks) > 0 {
				entries[1].raw[len(entries[1].raw)/2] ^= 1
				if _, err := qualifyFreshProcessHistory(entries, selection); err == nil {
					t.Fatal("corrupt output was hidden by a valid terminal")
				}
			}
			crossed := selection
			crossed.ComputerID = "other"
			if _, err := qualifyFreshProcessHistory(entries[:1], crossed); err == nil {
				t.Fatal("crossed old Computer identity admitted")
			}
		})
	}
}

func TestFreshProcessHistoryAdmitsAnUnnamedChunkOnlyBelowItsReservation(t *testing.T) {
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	value := terminalValue([]byte("retained output"), nil)
	key, err := recordKey(processIdentity(value.Scope, value.Intent.OperationID))
	if err != nil {
		t.Fatal(err)
	}
	reserved, err := encodeProcess(value.Scope, value.Intent)
	if err != nil {
		t.Fatal(err)
	}
	_, chunks, err := encodeProcessTerminal(value)
	if err != nil || len(chunks) != 1 {
		t.Fatal(len(chunks), err)
	}
	// A terminal of the same process that names no output.
	terminal, _, err := encodeProcessTerminal(terminalValue(nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	chunk := settledBytes{chunks[0].key, chunks[0].raw}
	if _, err := qualifyFreshProcessHistory([]settledBytes{chunk, {key, reserved}}, selection); err != nil {
		t.Fatalf("a chunk below its reservation refused: %v", err)
	}
	other := strings.Repeat("a", 64) + ".json"
	for name, entries := range map[string][]settledBytes{
		"no parent":                {chunk},
		"a terminal not naming it": {{key, terminal}, chunk},
		"another key":              {{key, reserved}, {other, chunks[0].raw}},
		"corrupt":                  {{key, reserved}, {chunks[0].key, chunks[0].raw[:len(chunks[0].raw)-1]}},
	} {
		if _, err := qualifyFreshProcessHistory(entries, selection); err == nil {
			t.Fatalf("%s was admitted", name)
		}
	}
}

func TestFreshProcessHistoryRefusesUnsupportedOrExcessInventory(t *testing.T) {
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	for _, entries := range [][]settledBytes{
		make([]settledBytes, 2),
		{{key: "unknown", raw: []byte(`{"schemaVersion":99,"kind":"workspace_connector_process","record":{}}`)}},
	} {
		if _, err := qualifyFreshProcessHistory(entries, selection); err == nil {
			t.Fatal("unsupported history escaped complete inventory qualification", err)
		}
	}
}

// legacyQualifyFreshProcessHistory is the qualifier exactly as it stood before
// streaming: it holds every record's bytes and qualifies them in one pass. It is
// the frozen oracle that the streaming qualifier must agree with, verdict for
// verdict and error for error, on every corpus the tests below build.
func legacyQualifyFreshProcessHistory(ctx context.Context, entries []settledBytes, selection SettledSelection, limit int) (bool, error) {
	if ctx == nil || ctx.Err() != nil {
		return false, unavailable()
	}
	if len(entries) > limit || !domain.Identifier(selection.OwnerID, 160) || !domain.Identifier(selection.ProfileID, 160) || !domain.Identifier(selection.ComputerID, 160) {
		return false, preservedRefusal()
	}
	unknownWrite := false
	parents := map[string]domain.Identity{}
	scratchParents := map[string]*domain.State{}
	cleanupChildren := map[string]*domain.ScratchCleanupState{}
	fileCleanupChildren := map[string]*domain.ScratchFileCleanupState{}
	mutationParents := map[string]*domain.State{}
	selfTestParents := map[string]*domain.SelfTestState{}
	selfTestMarkers := map[string]*domain.SelfTestMarker{}
	seen := map[string]bool{}
	expected := make([]legacyExpectedRecord, len(entries))
	for n, entry := range entries {
		if ctx.Err() != nil {
			return false, unavailable()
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
		if decodeStrict(entry.raw, &header) != nil {
			return false, preservedRefusal()
		}
		expected[n] = legacyExpectedRecord{Key: entry.key}
		var identity domain.Identity
		var cleanupKey string
		switch {
		case header.Version == 2 && header.Kind == "workspace_owner_mutation", header.Version == 3 && header.Kind == "workspace_connector_mutation", header.Version == scratchVersion && header.Kind == scratchKind:
			state, err := decode(entry.raw)
			if err != nil {
				return false, preservedRefusal()
			}
			identity = state.Binding().Identity
			mutationParents[entry.key] = state
			if header.Version == scratchVersion && header.Kind == scratchKind {
				scratchParents[entry.key] = state
			}
		case header.Version == scratchCleanupVersion && header.Kind == scratchCleanupKind:
			state, err := decodeScratchCleanup(entry.raw)
			if err != nil || state == nil {
				return false, preservedRefusal()
			}
			identity = state.Binding().Creation.Identity
			cleanupKey, err = scratchCleanupKey(identity)
			if err != nil {
				return false, preservedRefusal()
			}
			cleanupChildren[entry.key] = state
		case header.Version == scratchFileCleanupVersion && header.Kind == scratchFileCleanupKind:
			state, err := decodeScratchFileCleanup(entry.raw)
			if err != nil || state == nil {
				return false, preservedRefusal()
			}
			identity = state.Inventory().Creation.Creation.Identity
			cleanupKey, err = scratchCleanupKey(identity)
			if err != nil {
				return false, preservedRefusal()
			}
			fileCleanupChildren[entry.key] = state
		case header.Version == selfTestVersion && header.Kind == selfTestKind:
			state, err := decodeSelfTest(entry.raw)
			if err != nil || state == nil {
				return false, preservedRefusal()
			}
			identity = state.Binding().Identity
			selfTestParents[entry.key] = state
			cleanupKey, err = selfTestKey(identity)
			if err != nil {
				return false, preservedRefusal()
			}
		case header.Version == selfTestMarkerVersion && header.Kind == selfTestMarkerKind:
			marker, err := decodeSelfTestMarker(entry.raw)
			if err != nil || marker == nil {
				return false, preservedRefusal()
			}
			identity = marker.Binding().Identity
			cleanupKey, err = selfTestMarkerKey(marker.Binding())
			if err != nil {
				return false, preservedRefusal()
			}
			selfTestMarkers[entry.key] = marker
		case header.Version == 4 && header.Kind == "workspace_connector_process":
			scope, intent, err := decodeProcess(entry.raw)
			if err != nil {
				return false, preservedRefusal()
			}
			identity = processIdentity(scope, intent.OperationID)
			if intent.Seal.Write {
				unknownWrite = true
			}
		case (header.Version == 5 || header.Version == 6) && header.Kind == "workspace_connector_process_terminal":
			result, _, err := decodeProcessTerminal(entry.raw)
			if err != nil || result == nil {
				return false, preservedRefusal()
			}
			identity = processIdentity(result.Scope, result.Intent.OperationID)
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
		key, err := recordKey(identity)
		if cleanupKey != "" {
			key = cleanupKey
		}
		if err != nil || key != entry.key || identity.OwnerID != selection.OwnerID || identity.ProfileID != selection.ProfileID || identity.ComputerID != selection.ComputerID {
			return false, preservedRefusal()
		}
		expected[n].Identity = identity
	}
	for _, marker := range selfTestMarkers {
		if ctx.Err() != nil {
			return false, unavailable()
		}
		key, err := selfTestKey(marker.Binding().Identity)
		if err != nil {
			return false, preservedRefusal()
		}
		parent := selfTestParents[key]
		if parent != nil && parent.Binding() != marker.Binding() {
			return false, preservedRefusal()
		}
		if marker.Phase() == domain.SelfTestMarkerSelected {
			continue
		}
		if parent == nil || parent.Binding() != marker.Binding() || (parent.Phase() != domain.Completed && parent.Phase() != domain.Failed) {
			return false, preservedRefusal()
		}
	}
	for _, cleanup := range cleanupChildren {
		if ctx.Err() != nil {
			return false, unavailable()
		}
		binding := cleanup.Binding()
		parentKey, err := recordKey(binding.Creation.Identity)
		if err != nil {
			return false, preservedRefusal()
		}
		parent := scratchParents[parentKey]
		if parent == nil || parent.Phase() != domain.Completed || parent.Binding() != binding.Creation || parent.Receipt() == nil || parent.Receipt().Operation != domain.ScratchKind || parent.Receipt().Directory != binding.Directory {
			return false, preservedRefusal()
		}
	}
	for _, cleanup := range fileCleanupChildren {
		if ctx.Err() != nil {
			return false, unavailable()
		}
		inventory := cleanup.Inventory()
		parentKey, err := recordKey(inventory.Creation.Creation.Identity)
		if err != nil {
			return false, preservedRefusal()
		}
		fileKey, err := recordKey(inventory.Mutation.Identity)
		if err != nil {
			return false, preservedRefusal()
		}
		witness, err := domain.NewScratchFileInventory(scratchParents[parentKey], mutationParents[fileKey], inventory.File)
		if err != nil || witness == nil || *witness != inventory {
			return false, preservedRefusal()
		}
	}
	for n, entry := range entries {
		if ctx.Err() != nil {
			return false, unavailable()
		}
		if expected[n].Identity.OwnerID != "" {
			continue
		}
		var envelope processOutputEnvelope
		if decodeStrict(entry.raw, &envelope) != nil {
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
			return false, unavailable()
		}
		return false, preservedRefusal()
	}
	if ctx.Err() != nil {
		return false, unavailable()
	}
	if unknownWrite {
		return true, nil
	}
	return false, nil
}

// A nil repository cannot be inspected, so only a start that must not inspect
// succeeds over it.
func TestFreshHistoryInspectsOnlyForAFreshStart(t *testing.T) {
	selection := SettledSelection{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	var absent *Repository
	if unknown, err := absent.FreshHistory(context.Background(), false, selection); unknown || err != nil {
		t.Fatal("a start that is not fresh inspected history", unknown, err)
	}
	unknown, err := absent.FreshHistory(context.Background(), true, selection)
	var failure *Failure
	if unknown || !errors.As(err, &failure) || !strings.HasPrefix(err.Error(), "FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED\n") {
		t.Fatal("unreadable history did not refuse the fresh start", unknown, err)
	}
}

// legacyExpectedRecord is the input of the independent startup oracle.
type legacyExpectedRecord struct {
	Key string
	// OutputParent binds a chunk to an independently selected process result.
	OutputParent string `json:",omitempty"`
	Identity     domain.Identity
}

func legacyQualifyOutputs(ctx context.Context, entries []settledBytes, expected []legacyExpectedRecord) error {
	if ctx == nil || ctx.Err() != nil {
		return unavailable()
	}
	named := make(map[string]string)
	selected := make(map[string]legacyExpectedRecord, len(expected))
	byKey := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		if ctx.Err() != nil {
			return unavailable()
		}
		if _, exists := byKey[entry.key]; exists {
			return preservedRefusal()
		}
		byKey[entry.key] = entry.raw
	}
	for _, e := range expected {
		if ctx.Err() != nil {
			return unavailable()
		}
		selected[e.Key] = e
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return unavailable()
		}
		var header struct {
			Version uint8           `json:"schemaVersion"`
			Kind    string          `json:"kind"`
			Record  json.RawMessage `json:"record"`
		}
		if decodeStrict(entry.raw, &header) != nil {
			return preservedRefusal()
		}
		if (header.Version != 6 && header.Version != 5) || header.Kind != "workspace_connector_process_terminal" {
			continue
		}
		_, terminal, err := decodeProcessTerminal(entry.raw)
		if err != nil {
			return preservedRefusal()
		}
		for _, stream := range []struct {
			name   string
			chunks []processOutputDigest
		}{{"stdout", terminal.Record.Stdout}, {"stderr", terminal.Record.Stderr}} {
			for _, chunk := range stream.chunks {
				if ctx.Err() != nil {
					return unavailable()
				}
				key := processOutputKey(entry.key, stream.name, chunk)
				e, ok := selected[key]
				if !ok || e.OutputParent != entry.key || e.Identity != selected[entry.key].Identity || named[key] != "" {
					return preservedRefusal()
				}
				named[key] = entry.key
				if _, err := decodeProcessOutput(byKey[key], entry.key, stream.name, chunk); err != nil {
					return preservedRefusal()
				}
			}
		}
	}
	for _, e := range expected {
		if ctx.Err() != nil {
			return unavailable()
		}
		if e.OutputParent != "" && named[e.Key] != e.OutputParent {
			return preservedRefusal()
		}
	}
	return nil
}
