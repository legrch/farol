package workspace

import "testing"

func TestInspectReturnsTheNativeDirectoryBinding(t *testing.T) {
	s, _, _, _, _, q := contextFixture(t)
	s.workspace = &discoveryNative{}
	got, err := s.Inspect(t.Context(), InspectQuery(q))
	if err != nil || got == nil || got.Root != "/work" || got.RelativePath != q.RelativePath || got.CallID != q.CallID {
		t.Fatal(got, err)
	}
}
