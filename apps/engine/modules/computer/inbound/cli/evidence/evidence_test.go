package evidence

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/pkg/ipc"
)

type closer struct{ bytes.Buffer }

func (*closer) Close() error { return nil }

type broken struct{}

func (broken) Write([]byte) (int, error) { return 0, errors.New("gone") }
func (broken) Close() error              { return nil }

// owners reads "target" bodies as a publication to that target and answers it.
func owners(err error, seen *[]string) Dependencies {
	return Dependencies{
		Read: func(raw []byte) (service.PublishCommand, bool) {
			return service.PublishCommand{Target: string(raw)}, string(raw) != "invalid"
		},
		Publish: func(_ context.Context, cmd service.PublishCommand) (*service.PublishResult, error) {
			*seen = append(*seen, cmd.Target)
			if err != nil {
				return nil, err
			}
			return &service.PublishResult{FileName: "support.json", Bytes: 7, SHA256: "digest"}, nil
		},
	}
}

func run(d Dependencies, body string) (int, string) {
	out := &closer{}
	code := New(d).Run(nil, io.NopCloser(strings.NewReader(body)), out, io.Discard)
	return code, out.String()
}

func TestItAnswersOneLine(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		exit int
		line string
	}{
		"a receipt":    {nil, 0, `{"fileName":"support.json","bytes":7,"sha256":"digest"}`},
		"a refusal":    {failure.New(failure.Refused, "SUPPORT_EXPORT_TOO_LARGE"), 1, `{"code":"SUPPORT_EXPORT_TOO_LARGE"}`},
		"an unknown":   {failure.New(failure.Unknown, codeUnknown), 1, `{"code":"` + codeUnknown + `"}`},
		"another fail": {errors.New("/private/path"), 1, `{"code":"` + codeUnknown + `"}`},
	} {
		var seen []string
		exit, out := run(owners(c.err, &seen), "request")
		if exit != c.exit || out != c.line+"\n" || len(seen) != 1 || seen[0] != "request" {
			t.Fatal(name, exit, out, seen)
		}
	}
}

func TestABadRequestPublishesNothing(t *testing.T) {
	for name, body := range map[string]string{"invalid": "invalid", "too long": strings.Repeat("x", ipc.MaxFrameBytes+1)} {
		var seen []string
		if exit, out := run(owners(nil, &seen), body); exit != 1 || out != `{"code":"`+codeFailed+"\"}\n" || len(seen) != 0 {
			t.Fatal(name, exit, out, seen)
		}
	}
}

func TestAnArgumentOrALostReceipt(t *testing.T) {
	var seen []string
	d := owners(nil, &seen)
	out := &closer{}
	if exit := New(d).Run([]string{"x"}, nil, out, io.Discard); exit != 2 || out.Len() != 0 || len(seen) != 0 {
		t.Fatal(exit, out.String(), seen)
	}
	if exit := New(d).Run(nil, io.NopCloser(strings.NewReader("request")), broken{}, io.Discard); exit != 3 || len(seen) != 1 {
		t.Fatal(exit, seen)
	}
	if New(Dependencies{}).Name != Name {
		t.Fatal(Name)
	}
}
