package session

import (
	"maps"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

// spelled compares an accepted value with a row, which holds a long one as its
// digest.
func spelled(t *testing.T, name string, row any, value codec.Object, err error) {
	t.Helper()
	want := members(row)
	switch code := str(want["code"]); {
	case code != "" || err != nil:
		if err == nil || err.Error() != code {
			t.Errorf("%s: %v want %q", name, err, code)
		}
		return
	}
	got := Encode(value)
	if text, ok := want["json"].(string); ok {
		if string(got) != text {
			t.Errorf("%s:\n%s\nwant %s", name, got, text)
		}
		return
	}
	if digestOf(got) != str(want["sha256"]) || float64(len(got)) != want["bytes"] {
		t.Errorf("%s: %d bytes %.300s want %v", name, len(got), got, want)
	}
}

func checkpointRows(t *testing.T, section string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, raw := range elements(t, rows(t, "checkpoint")[section]) {
		out = append(out, members(raw))
	}
	return out
}

func TestContentRows(t *testing.T) {
	for i, row := range checkpointRows(t, "contents") {
		content, err := ValidateContent(parsed(t, row["candidate"]), int(row["maximum"].(float64)))
		name := str(row["candidate"])
		spelled(t, string(Encode(float64(i)))+" "+name[:min(len(name), 200)], row["verdict"], content.Value(), err)
	}
}

func TestEnvelopeRows(t *testing.T) {
	for i, row := range checkpointRows(t, "envelopes") {
		envelope, err := ValidateEnvelope(parsed(t, row["candidate"]), int(row["maximum"].(float64)))
		name := str(row["candidate"])
		spelled(t, string(Encode(float64(i)))+" "+name[:min(len(name), 300)], row["verdict"], envelope.Value(), err)
		if err != nil {
			continue
		}
		identity := envelope.Identity()
		if identity != (CheckpointIdentity{envelope.CheckpointID, envelope.OperationID, envelope.Binding, envelope.Epoch, envelope.Source, envelope.SourceBoundary}) {
			t.Errorf("%d: identity %+v", i, identity)
		}
	}
}

func rowInput(t *testing.T) (Content, Metadata) {
	t.Helper()
	input := checkpointRows(t, "inputs")[0]
	content, err := ValidateContent(parsed(t, input["content"]), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	m := members(input["metadata"])
	return content, Metadata{
		str(m["checkpointId"]), str(m["providerOperationId"]), optional(m["parentCheckpointId"]),
		str(m["sourceCursor"]), m["createdAt"].(float64),
	}
}

func TestNewEnvelopeRows(t *testing.T) {
	content, metadata := rowInput(t)
	for i, row := range checkpointRows(t, "created") {
		envelope, err := NewEnvelope(rowSession(row["session"]), content, metadata)
		spelled(t, string(Encode(row["session"])), row["verdict"], envelope.Value(), err)
		if err == nil && envelope.SchemaVersion != 1 {
			t.Errorf("%d: a new envelope is schema 1", i)
		}
	}
}

func TestRowsCoverEveryCheckpointCode(t *testing.T) {
	seen := map[string]bool{}
	document := rows(t, "checkpoint")
	for _, section := range document {
		for _, raw := range section.([]any) {
			if code := str(members(members(raw)["verdict"])["code"]); code != "" {
				seen[code] = true
			}
		}
	}
	want := declaredCodes(t, "The refusals of checkpoint validation and reconciliation.")
	if got := slices.Sorted(maps.Keys(seen)); !slices.Equal(got, want) {
		t.Errorf("rows %v declared %v", got, want)
	}
}

// The budget is checked before the schema, and an unusable budget refuses.
func TestContentBudget(t *testing.T) {
	content, _ := rowInput(t)
	size := len(Encode(content.Value()))
	for maximum, want := range map[int]error{
		size:        nil,
		size - 1:    domain.ErrCheckpointContentOversized,
		0:           domain.ErrCheckpointContentOversized,
		-1:          domain.ErrCheckpointContentOversized,
		largest:     nil,
		largest + 1: domain.ErrCheckpointContentOversized,
	} {
		if _, err := ValidateContent(content.Value(), maximum); err != want {
			t.Errorf("%d: %v", maximum, err)
		}
	}
	if _, err := ValidateContent(nil, 3); err != domain.ErrCheckpointContentOversized {
		t.Error("size comes first")
	}
}

// An envelope holds its own copy of what it was made from.
func TestNewEnvelopeOwnsWhatItKeeps(t *testing.T) {
	parent := "parent"
	content := Content{
		Goal:                "g",
		ActiveConstraints:   []string{"a"},
		LatestCorrections:   []string{"b"},
		KeyDecisions:        []string{"c"},
		CompletedWork:       []Evidence{{"done", []string{"ref"}}},
		UnfinishedWork:      []string{"d"},
		UnresolvedQuestions: []string{"e"},
		UnknownOutcomes:     []Unresolved{{"op", "f"}},
		ArtifactRefs:        []Reference{{"g", "available"}},
		AttachmentRefs:      []Reference{{"h", "available"}},
		NextSafeStep:        "n",
	}
	s := Session{
		phase:     Validated,
		epoch:     1,
		operation: &Operation{},
	}
	envelope, err := NewEnvelope(s, content, Metadata{ParentCheckpointID: &parent})
	if err != nil {
		t.Fatal(err)
	}
	before := string(Encode(envelope.Value()))
	parent = "changed"
	for _, list := range [][]string{content.ActiveConstraints, content.LatestCorrections, content.KeyDecisions,
		content.UnfinishedWork, content.UnresolvedQuestions, content.CompletedWork[0].EvidenceRefs} {
		list[0] = "changed"
	}
	content.CompletedWork[0].Description, content.UnknownOutcomes[0].Description = "changed", "changed"
	content.ArtifactRefs[0].Reference, content.AttachmentRefs[0].Reference = "changed", "changed"
	if after := string(Encode(envelope.Value())); after != before {
		t.Errorf("the input reaches the envelope: %s", after)
	}
	*envelope.ParentCheckpointID, envelope.Content.CompletedWork[0].EvidenceRefs[0] = "mine", "mine"
	if parent != "changed" || content.CompletedWork[0].EvidenceRefs[0] != "changed" {
		t.Error("the envelope reaches the input")
	}
}
