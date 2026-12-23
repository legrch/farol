package session

import "testing"

func texts(value any) []string {
	list, _ := value.([]any)
	out := []string{}
	for _, item := range list {
		out = append(out, str(item))
	}
	return out
}

func rowEvidence(value any) []Evidence {
	list, _ := value.([]any)
	out := []Evidence{}
	for _, item := range list {
		f := members(item)
		out = append(out, Evidence{str(f["description"]), texts(f["evidenceRefs"])})
	}
	return out
}

func rowUnresolved(value any) []Unresolved {
	list, _ := value.([]any)
	out := []Unresolved{}
	for _, item := range list {
		f := members(item)
		out = append(out, Unresolved{str(f["operationRef"]), str(f["description"])})
	}
	return out
}

// Reconcile takes content as it is, so the rows are read without the schema.
func rowContent(value any) Content {
	f := members(value)
	references := func(value any) []Reference {
		var out []Reference
		list, _ := value.([]any)
		for _, item := range list {
			r := members(item)
			out = append(out, Reference{str(r["reference"]), str(r["availability"])})
		}
		return out
	}
	return Content{
		Goal: str(f["goal"]), ActiveConstraints: texts(f["activeConstraints"]),
		LatestCorrections: texts(f["latestCorrections"]), KeyDecisions: texts(f["keyDecisions"]),
		CompletedWork: rowEvidence(f["completedWork"]), UnfinishedWork: texts(f["unfinishedWork"]),
		UnresolvedQuestions: texts(f["unresolvedQuestions"]), UnknownOutcomes: rowUnresolved(f["unknownOutcomes"]),
		ArtifactRefs: references(f["artifactRefs"]), AttachmentRefs: references(f["attachmentRefs"]), NextSafeStep: str(f["nextSafeStep"]),
	}
}

func TestReconcileRows(t *testing.T) {
	for i, row := range checkpointRows(t, "reconciled") {
		content := rowContent(parsed(t, row["content"]))
		f := members(parsed(t, row["facts"]))
		facts := Facts{texts(f["receipts"]), rowEvidence(f["carriedWork"]), rowUnresolved(f["unresolved"])}
		kept := string(Encode(content.Value()))
		reconciled, err := Reconcile(content, facts, int(row["maximum"].(float64)))
		name := str(row["facts"])
		spelled(t, string(Encode(float64(i)))+" "+name[:min(len(name), 300)], row["verdict"], reconciled.Value(), err)
		if string(Encode(content.Value())) != kept {
			t.Errorf("%d: the given content changed", i)
		}
	}
}
