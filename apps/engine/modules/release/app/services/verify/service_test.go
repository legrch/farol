package verify

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// fake is a stage with one extraction that ends as it is told.
type fake struct {
	client.PackageExtraction
	begin, extract, remove error
	steps                  []string
}

func (f *fake) Begin(context.Context, string, string, download.Archive) (client.PackageExtraction, error) {
	if f.begin != nil {
		return nil, f.begin
	}
	return f, nil
}

func (f *fake) Cleanup(_ context.Context, root string) lease.Report {
	return lease.Report{Reclaimed: []string{root}}
}

func (f *fake) Root() string { return "/x" }

func (f *fake) Extract(context.Context) ([]byte, error) {
	f.steps = append(f.steps, "extract")
	return []byte("{}"), f.extract
}

func (f *fake) Close() { f.steps = append(f.steps, "close") }

func (f *fake) Remove() error {
	f.steps = append(f.steps, "remove")
	return f.remove
}

func TestAPackageThatIsNotTakenIsRemoved(t *testing.T) {
	disk := download.Refuse(selection.DiskFull, download.ReasonDisk)
	unknown := download.Uncertain(download.ReasonCleanup)
	mismatch := download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	for name, row := range map[string]struct {
		stage fake
		want  *download.Failure
		steps []string
	}{
		"no folder":             {fake{begin: disk}, disk, nil},
		"the extractor failed":  {fake{extract: disk}, disk, []string{"extract", "remove", "close"}},
		"it wrote other paths":  {fake{}, mismatch, []string{"extract", "remove", "close"}},
		"the folder stays":      {fake{remove: unknown}, unknown, []string{"extract", "remove", "close"}},
		"a child may still run": {fake{extract: unknown, remove: unknown}, unknown, []string{"extract", "remove", "close"}},
	} {
		result, err := New(&row.stage).Verify(t.Context(), VerifyCommand{})
		var failure *download.Failure
		if result != nil || !errors.As(err, &failure) || *failure != *row.want || !slices.Equal(row.stage.steps, row.steps) {
			t.Errorf("%s: %+v, %v, %v", name, result, err, row.stage.steps)
		}
	}
}

func TestCleanupReportsTheStage(t *testing.T) {
	result, err := New(&fake{}).Cleanup(t.Context(), CleanupCommand{Root: "/root"})
	if err != nil || !slices.Equal(result.Report.Reclaimed, []string{"/root"}) {
		t.Fatalf("%+v %v", result, err)
	}
}
