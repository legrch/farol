package policy

import (
	"context"
	"reflect"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestListKeepsTheSelectedDescriptor(t *testing.T) {
	legacy, root := &fileOwnerDouble{}, &fileOwnerDouble{}
	owners := &Client{
		LegacyRead: legacy,
		RootRead:   root,
	}
	d := clientport.Descriptor{
		FilePolicy:  authority.RootScopedFiles,
		DeniedPaths: []string{"private"},
	}
	_, err := owners.List(context.Background(), clientport.ListRequest{Workspace: d})
	if err != nil || legacy.lists != 0 || root.lists != 1 || !reflect.DeepEqual(root.descriptor, d) {
		t.Fatal(legacy, root, err)
	}
}
