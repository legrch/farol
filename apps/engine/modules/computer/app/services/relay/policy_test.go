package relay

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestPolicyWidensOnlyAnApprovedWrite(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	read, ownership, err := s.policy(w.approval, []string{"work"}, false)
	if err != nil || ownership != authority.NoOwnership || slices.Contains(read.Capabilities, authority.Write) || read.Workspaces[0].Access != authority.ReadAccess {
		t.Fatal("read", read, err)
	}
	write, ownership, err := s.policy(w.approval, []string{"work"}, true)
	if err != nil || ownership != authority.TaskOwnership || !slices.Contains(write.Capabilities, authority.Write) || write.Workspaces[0].Access != authority.WriteAccess {
		t.Fatal("write", write, err)
	}
	for name, change := range map[string]func(*authority.Approval) []string{
		"capability": func(a *authority.Approval) []string {
			a.Capabilities = []authority.Capability{authority.List, authority.Read}
			return []string{"work"}
		},
		"access": func(a *authority.Approval) []string {
			a.Workspaces[0].Access = authority.ReadAccess
			return []string{"work"}
		},
		"workspace": func(*authority.Approval) []string { return []string{"other"} },
	} {
		approval := w.approval.Clone()
		ids := change(&approval)
		if _, ownership, err := s.policy(approval, ids, true); !errors.Is(err, errUnavailable) || ownership != authority.NoOwnership {
			t.Fatal(name, err)
		}
	}
}
