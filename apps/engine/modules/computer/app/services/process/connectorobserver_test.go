package process

import (
	"context"
	"testing"
)

func TestObserverOperationsBindTheOriginalChildOnce(t *testing.T) {
	f := newOwnedFixture(t, nil, nil, true)
	connected, read := connectorReadSelectionDouble(f.clock, f.lease.execution)
	out, err := f.s.ConnectorObserver(context.Background(), ConnectorObserverQuery{Current: connected, Workspace: workspaceFixture(f.s, read)})
	if err != nil || out == nil || out.Observer == nil {
		t.Fatal("connector observer not bound", err)
	}
	ordinary := readAuthority(f.clock, f.lease.execution)
	bound, err := f.s.Observer(context.Background(), ObserverQuery{Current: ordinary, Workspace: workspaceFixture(f.s, ordinary)})
	if err != nil || bound == nil || bound.Observer == nil {
		t.Fatal("observer not bound", err)
	}
	if out, err := f.s.Observer(context.Background(), ObserverQuery{}); out != nil || err == nil {
		t.Fatal("observer bound without a selection", err)
	}
	if out, err := f.s.ConnectorObserver(context.Background(), ConnectorObserverQuery{}); out != nil || err == nil {
		t.Fatal("connector observer bound without a selection", err)
	}
}
