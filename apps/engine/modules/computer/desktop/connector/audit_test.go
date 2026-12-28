package connector

import (
	"context"
	"errors"
	"slices"
	"testing"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/pkg/envelope"
)

func TestAuditExcerptOmitsEmptyFields(t *testing.T) {
	got := auditExcerptWire(processsvc.AuditExcerpt{State: "available", Text: "x"})
	if got.State != "available" || got.Reason != nil || got.Text == nil || *got.Text != "x" {
		t.Fatal("excerpt", got)
	}
}

type carriedLog struct {
	closed  int
	stopped []bool
}

func (*carriedLog) Host() map[string]envelope.Method {
	return map[string]envelope.Method{"operation.log.flush": {}}
}
func (*carriedLog) Socket(envelope.Method) map[string]envelope.Method { return nil }
func (l *carriedLog) Close()                                          { l.closed++ }
func (l *carriedLog) Stopped(confirmed bool)                          { l.stopped = append(l.stopped, confirmed) }

func TestTheConnectorCarriesTheOperationsLog(t *testing.T) {
	d := connectorDependencies(t)
	d.Admission = &connectorOpenAdmission{}
	c, err := New(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	log := &carriedLog{}
	c.Log = log
	if _, offered := c.Methods()["operation.log.flush"]; !offered {
		t.Fatal("not on the host pipe")
	}
	if c.ProcessEnd(context.Background(), "operation", "build", "runtime") != nil {
		t.Fatal("an end nobody observed")
	}
	if err := c.Shutdown(); err != nil || log.closed != 1 {
		t.Fatal("not closed with the connector", err, log.closed)
	}
	if c.ProcessEnd(context.Background(), "operation", "build", "runtime") != nil {
		t.Fatal("read after the lifetime")
	}
}

func TestTheConnectorTellsTheLogHowTheStopEnded(t *testing.T) {
	log := &carriedLog{}
	(&Connector{}).Stopped(nil)
	var none *Connector
	none.Stopped(nil)
	c := &Connector{}
	c.Log = log
	c.Stopped(nil)
	c.Stopped(errors.New("one owner did not confirm"))
	if !slices.Equal(log.stopped, []bool{true, false}) {
		t.Fatal(log.stopped)
	}
}
