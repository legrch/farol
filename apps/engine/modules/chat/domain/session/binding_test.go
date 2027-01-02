package session

import "testing"

func rowBinding(value any) Binding {
	f := members(value)
	return Binding{
		str(f["ownerId"]), str(f["taskId"]), str(f["hostThreadId"]), str(f["sessionId"]),
		str(f["providerProfileId"]), str(f["modelId"]), str(f["mode"]),
	}
}

func rowRequest(value any) Request {
	f := members(value)
	return Request{str(f["operationId"]), Source(str(f["source"])), str(f["sourceBoundary"])}
}

func TestBindingRows(t *testing.T) {
	document := rows(t, "session")
	bindings := elements(t, document["bindings"])
	base := rowBinding(members(bindings[0])["binding"])
	for i, raw := range bindings {
		row := members(raw)
		b := rowBinding(row["binding"])
		if got := [3]bool{b.Valid(), base == b, base.SameSession(b)}; got != [3]bool{row["valid"] == true, row["same"] == true, row["sameSession"] == true} {
			t.Errorf("binding %d %q: %v", i, Encode(b.Value()), got)
		}
		if read, ok := ReadBinding(b.Value()); ok != readable(b) || (ok && read != b) {
			t.Errorf("binding %d read: %v %v", i, read, ok)
		}
	}
}

// readable is the schema's bound, which counts code points.
func readable(b Binding) bool {
	for _, field := range []string{b.OwnerID, b.TaskID, b.HostThreadID, b.SessionID, b.ProviderProfileID, b.ModelID, b.Mode} {
		if field == "" || points(field) > 160 {
			return false
		}
	}
	return true
}

func TestRequestRows(t *testing.T) {
	requests := elements(t, rows(t, "session")["requests"])
	base := rowRequest(members(requests[0])["request"])
	for i, raw := range requests {
		row := members(raw)
		r := rowRequest(row["request"])
		if r.Valid() != (row["valid"] == true) || (base == r) != (row["same"] == true) {
			t.Errorf("request %d %q: valid=%v", i, Encode(r.Value()), r.Valid())
		}
		read, ok := ReadRequest(r.Value())
		want := r.Source.Valid() && r.OperationID != "" && points(r.OperationID) <= 160 && r.SourceBoundary != "" && points(r.SourceBoundary) <= 160
		if ok != want || (ok && read != r) {
			t.Errorf("request %d read: %v %v", i, read, ok)
		}
	}
}

// The mode is the last segment of the model, as earlier versions named the
// contexts that are still on disk.
func TestNamesBindingsAsEarlierVersionsDid(t *testing.T) {
	binding := Binding{
		OwnerID:           "owner-1",
		TaskID:            "thread-1",
		HostThreadID:      "thread-1",
		SessionID:         "thread-1",
		ProviderProfileID: "profile-1",
		ModelID:           "chatgpt-web/model-1",
		Mode:              "model-1",
	}
	named := func(model string) Binding { return ThreadBinding("owner-1", "profile-1", "thread-1", model) }
	if got := named(binding.ModelID); got != binding {
		t.Errorf("%+v", got)
	}
	for model, mode := range map[string]string{
		"plain": "plain",
		"a/":    "default",
	} {
		if got := named(model); got.Mode != mode {
			t.Errorf("%s: %s", model, got.Mode)
		}
	}
	stored := Binding{
		OwnerID:           "owner-desktop",
		TaskID:            "thread-1",
		HostThreadID:      "thread-1",
		SessionID:         "thread-1",
		ProviderProfileID: "profile-isolated-farol",
		ModelID:           "chatgpt",
		Mode:              "chatgpt",
	}
	if got := StoredBinding("thread-1"); got != stored {
		t.Errorf("%+v", got)
	}
}
