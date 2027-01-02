package policy

import (
	"context"
	"errors"
	"reflect"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type searchFileOwnerDouble struct {
	fileOwnerDouble
	calls    int
	ctx      context.Context
	request  clientport.SearchRequest
	response *clientport.SearchResponse
	err      error
}

func (d *searchFileOwnerDouble) Search(ctx context.Context, request clientport.SearchRequest) (*clientport.SearchResponse, error) {
	d.calls++
	d.ctx, d.request = ctx, request
	return d.response, d.err
}

func TestPoliciesSearchPreservesSelectedProducer(t *testing.T) {
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		t.Run(string(policy), func(t *testing.T) {
			legacy, root := &searchFileOwnerDouble{}, &searchFileOwnerDouble{}
			owners := &Client{
				LegacyRead: legacy,
				RootRead:   root,
			}
			chosen, unused := legacy, root
			if policy == authority.RootScopedFiles {
				chosen, unused = root, legacy
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			request := clientport.SearchRequest{
				Workspace: clientport.Descriptor{
					FilePolicy: policy,
					Root:       "/synthetic/work",
					ApprovedRoot: workspace.Root{
						Path:   "/synthetic/work",
						Device: "1",
						Inode:  "2",
					},
					DeniedPaths:    []string{"private"},
					ExactFilePaths: []string{"selected"},
				},
				RelativePath: "selected",
				Pattern:      "Farol",
			}
			chosen.response = &clientport.SearchResponse{}
			result, err := owners.Search(ctx, request)
			if err != nil || result != chosen.response || chosen.calls != 1 || unused.calls != 0 || chosen.ctx != ctx || !reflect.DeepEqual(chosen.request, request) {
				t.Fatal("search lost policy, request, context or result")
			}
			chosen.err = errors.New("selected failure")
			if _, err := owners.Search(ctx, request); err != chosen.err || unused.calls != 0 {
				t.Fatal("search failure changed or fell back")
			}
		})
	}
}

func TestPoliciesSearchRefusesUnknownPolicy(t *testing.T) {
	unused := &searchFileOwnerDouble{}
	owners := &Client{
		LegacyRead: unused,
		RootRead:   unused,
	}
	if _, err := owners.Search(context.Background(), clientport.SearchRequest{Workspace: clientport.Descriptor{FilePolicy: "unknown"}}); err == nil || unused.calls != 0 {
		t.Fatal("unknown policy accepted", err, unused.calls)
	}
}

func TestSearchRoutesByFilePolicy(t *testing.T) {
	ctx := context.Background()

	search := func(p authority.FilePolicy) clientport.SearchRequest {
		return clientport.SearchRequest{Workspace: clientport.Descriptor{FilePolicy: p}}
	}

	checkPolicy(t, "search", func(o *Client, p authority.FilePolicy) error {
		_, err := o.Search(ctx, search(p))
		return err
	})
}
