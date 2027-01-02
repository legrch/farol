package launch

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/legrch/netgex/command"
)

// untouched fails the test run when a stream is used at all.
type untouched struct{}

func (untouched) Read([]byte) (int, error)  { panic("stdin was read") }
func (untouched) Write([]byte) (int, error) { panic("stdout was written") }
func (untouched) Close() error              { panic("a stream was closed") }

func TestDispatchAnswersAnUnownedArgumentWithTheUsageLine(t *testing.T) {
	calls := 0
	commands, err := command.New(command.Command{
		Name: "go",
		Run: func(args []string, in io.ReadCloser, out io.WriteCloser, _ io.Writer) int {
			calls++
			if !slices.Equal(args, []string{"x"}) || in != io.ReadCloser(untouched{}) || out != io.WriteCloser(untouched{}) {
				t.Errorf("arguments %q, streams %T %T", args, in, out)
			}
			return 7
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var diagnostics bytes.Buffer
	if code := Dispatch(commands, []string{"go", "x"}, untouched{}, untouched{}, &diagnostics); code != 7 || calls != 1 || diagnostics.Len() != 0 {
		t.Fatalf("an owned argument: code %d, %d calls, diagnostics %q", code, calls, diagnostics.String())
	}
	for name, refused := range map[string]struct {
		table command.Table
		args  []string
	}{
		"no arguments":        {commands, nil},
		"an unknown argument": {commands, []string{"stop"}},
		// What a table that cannot be built leaves.
		"no table": {command.Table{}, []string{"go", "x"}},
	} {
		diagnostics.Reset()
		if code := Dispatch(refused.table, refused.args, untouched{}, untouched{}, &diagnostics); code != 2 || diagnostics.String() != "usage: farol serve --state-directory <path> --owner <id> --home <path>, serve --check-settings <path>, or run --state-directory <path> [--home <path>]\n" {
			t.Errorf("%s: code %d, diagnostics %q", name, code, diagnostics.String())
		}
	}
	if calls != 1 {
		t.Fatal("a command ran for an unowned argument")
	}
}
