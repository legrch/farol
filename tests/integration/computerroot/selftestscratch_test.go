package computerroot_test

import (
	"context"
	"strconv"
	"testing"

	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestColdScratchObservationRejectsOrdinaryMutationWithMatchingIdentity(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000005"
	s, _, journal, native, in := settingsEditFixture(t)
	in.RelativePath = state.ScratchPath(id)
	if out, err := s.edit(context.Background(), id, in); err != nil || out == nil || out.Phase != "completed" {
		t.Fatal("ordinary edit fixture failed", out, err)
	}
	reader, err := settingsMutationIngress(s.computer, *s.dependencies)
	if err != nil {
		t.Fatal(err)
	}
	generation, err := strconv.ParseUint(in.Publication.Generation, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := reader.observe(context.Background(), settingsRead(id, in)); err != nil || out == nil || out.Phase != "completed" {
		t.Fatal("original ordinary edit was not observable", out, err)
	}
	if out, err := reader.observeSelfTestScratch(context.Background(), id, in.WorkspaceId, generation); err == nil || out != nil {
		t.Fatal("cold reader accepted an ordinary edit as scratch", out, err)
	}
	if native.calls != 1 || journal.admits != 1 || journal.saves != 1 {
		t.Fatal("read-only observation changed the original operation")
	}
}
