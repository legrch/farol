//go:build linux && farol_linux_desk

package host

import (
	"bytes"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/legrch/farol/pkg/trace"
)

// sender answers from the disposable machine: its GitHub is a folder, and no
// connection is ever made.
func sender(*http.Transport) func(*http.Request) (*http.Response, error) {
	return func(request *http.Request) (*http.Response, error) {
		name := path.Base(request.URL.Path)
		if query := request.URL.RawQuery; query != "" {
			name += "?" + query
		}
		trace.Step("request " + name)
		data, found, err := trace.Answer(request.URL.String())
		if err != nil {
			return nil, err
		}
		response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data))}
		if !found {
			response.StatusCode = http.StatusNotFound
		}
		if strings.HasSuffix(name, ".zip") {
			response.Body = &arriving{data: data, step: "body " + name}
		}
		return response, nil
	}
}

// arriving is an archive in two parts, with a step between them: a kill there
// leaves the first one in the file.
type arriving struct {
	data []byte
	at   int
	step string
}

func (a *arriving) Read(p []byte) (int, error) {
	half := len(a.data) / 2
	end := len(a.data)
	if a.at < half {
		end = half
	} else if a.at == half {
		trace.Step(a.step)
		if trace.Cut() {
			return 0, io.ErrUnexpectedEOF
		}
	}
	count := copy(p, a.data[a.at:end])
	a.at += count
	if count == 0 && len(p) > 0 {
		return 0, io.EOF
	}
	return count, nil
}

func (*arriving) Close() error { return nil }
