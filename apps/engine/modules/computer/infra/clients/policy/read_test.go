package policy

import (
	"context"
	"reflect"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

func TestPoliciesSelectSameCapturedModeWithoutDroppingRestrictions(t *testing.T) {
	for _, mode := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		legacy, root := &fileOwnerDouble{}, &fileOwnerDouble{}
		owners := &Client{
			LegacyRead:     legacy,
			RootRead:       root,
			LegacyMutation: legacy,
			RootMutation:   root,
		}
		d := clientport.Descriptor{
			FilePolicy: mode,
			Root:       "/synthetic/work",
			ApprovedRoot: workspace.Root{
				Path:   "/synthetic/work",
				Device: "1",
				Inode:  "2",
			},
			DeniedPaths:    []string{"private"},
			ExactFilePaths: []string{"selected"},
		}
		if _, err := owners.Read(context.Background(), clientport.ReadRequest{
			Workspace:    d,
			RelativePath: "selected",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := owners.List(context.Background(), clientport.ListRequest{
			Workspace:    d,
			RelativePath: ".",
		}); err != nil {
			t.Fatal(err)
		}
		md := clientport.MutationDescriptor{
			FilePolicy:       mode,
			Root:             d.Root,
			ApprovedRoot:     d.ApprovedRoot,
			DeniedPaths:      d.DeniedPaths,
			WriteDeniedPaths: []string{"readonly"},
		}
		r := clientport.MutationRequest{
			Workspace: md,
			Operation: mutation.Write{
				RelativePath: "selected",
				Content:      "synthetic",
			},
			BeforePublish: func(context.Context) error { return nil },
		}
		if _, err := owners.Mutate(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		chosen, unused := legacy, root
		if mode == authority.RootScopedFiles {
			chosen, unused = root, legacy
		}
		if chosen.reads != 1 || chosen.lists != 1 || chosen.mutations != 1 || unused.reads+unused.lists+unused.mutations != 0 || !reflect.DeepEqual(chosen.descriptor, d) || !reflect.DeepEqual(chosen.mutation.Workspace, md) || chosen.mutation.BeforePublish == nil || !reflect.DeepEqual(chosen.mutation.Operation, r.Operation) {
			t.Fatal("policy route fell back or lost the original descriptor/guard")
		}
	}
}
