package publication

import (
	"errors"
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

type folderSelection struct {
	calls    int
	approval *authority.Approval
}

func (f *folderSelection) Project(authority.Approval) *authority.Approval {
	f.calls++
	return f.approval
}

func TestSessionChecksTheLeaseBeforeProjecting(t *testing.T) {
	for _, name := range []string{"withdrawn", "refused"} {
		t.Run(name, func(t *testing.T) {
			h := newLeasing(t)
			selection := &folderSelection{approval: &h.approval}
			s := Session[int]{
				Publications: h.svc,
				Authority:    h.svc.Approval,
				Projection:   selection,
			}
			wantCalls := 1
			switch name {
			case "withdrawn":
				if _, err := h.svc.Withdraw(); err != nil {
					t.Fatal(err)
				}
				wantCalls = 0
			case "refused":
				selection.approval = nil
			}
			err := s.WithApproval(t.Context(), capabilityport.WithApprovalParams{
				Publication: leasePublication,
				Inspect: func(*authority.Approval) error {
					t.Fatal("inspected a withheld approval")
					return nil
				},
			})
			if !errors.As(err, new(*domain.WorkspaceFailure)) || selection.calls != wantCalls || h.ownerReads != 1 {
				t.Fatal(err, selection.calls, h.ownerReads)
			}
		})
	}
}

func TestSessionInspectsAnIndependentProjectedCopy(t *testing.T) {
	h := newLeasing(t)
	h.approval.Capabilities = append(h.approval.Capabilities, authority.Read)
	h.svc.known.Approval = h.approval.Clone()
	chosen := h.approval.Clone()
	chosen.Capabilities = chosen.Capabilities[:1]
	selection := &folderSelection{approval: &chosen}
	s := Session[int]{
		Publications: h.svc,
		Authority:    h.svc.Approval,
		Projection:   selection,
	}
	cause := errors.New("inspection refused")
	err := s.WithApproval(t.Context(), capabilityport.WithApprovalParams{
		Publication: leasePublication,
		Inspect: func(a *authority.Approval) error {
			if !reflect.DeepEqual(*a, chosen) || &a.Capabilities[0] == &chosen.Capabilities[0] || !readHeld(&h.projection) {
				t.Fatal("expected the narrowed approval under the lease", a)
			}
			return cause
		},
	})
	if err != cause || chosen.Capabilities[0] != authority.List || h.approval.Capabilities[0] != authority.List {
		t.Fatal(err, chosen, h.approval)
	}
}
