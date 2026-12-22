package process

import (
	"errors"
	"testing"

	computer "github.com/legrch/farol/modules/computer/contracts/process"
	"github.com/legrch/farol/modules/task/domain/task"
)

func TestOpenAdaptsOnlyAnOpenedContract(t *testing.T) {
	s := Selection{"operation", "runtime", "session", "model", "authority"}
	if c, err := Open(Lease{}, s); c != nil || !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(c, err)
	}
	refused := errors.New("controlled composition refusal")
	if c, err := Open(Lease{Open: func() (*computer.Contract, error) { return new(computer.Contract), refused }}, s); c != nil || err != refused {
		t.Fatal(c, err)
	}
	if c, err := Open(Lease{Open: func() (*computer.Contract, error) { return nil, nil }}, s); c != nil || !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(c, err)
	}
	c, err := Open(Lease{Open: func() (*computer.Contract, error) { return new(computer.Contract), nil }}, s)
	if err != nil || c.Selection() != s {
		t.Fatal(c, err)
	}
}
