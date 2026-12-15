package desktop

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestShapedResult(t *testing.T) {
	boom := errors.New("boom")
	t.Run("error passes through before any shape check", func(t *testing.T) {
		out, err := ShapedResult("ChatArchiveListRequest", map[string]any{"bad": 1}, boom)
		if out != nil || err != boom {
			t.Fatal("error not passed through", out, err)
		}
	})
	t.Run("unmarshalable value is an error", func(t *testing.T) {
		out, err := ShapedResult("ChatArchiveListRequest", make(chan int), nil)
		if out != nil || err == nil {
			t.Fatal("unmarshalable value admitted", out, err)
		}
	})
	t.Run("invalid response shape is an error", func(t *testing.T) {
		out, err := ShapedResult("ChatArchiveListRequest", map[string]any{"after": 1}, nil)
		if out != nil || err == nil {
			t.Fatal("invalid response shape admitted", out, err)
		}
	})
	t.Run("unknown shape is an error", func(t *testing.T) {
		out, err := ShapedResult("NoSuchShape", wire.ChatArchiveListRequest{}, nil)
		if out != nil || err == nil {
			t.Fatal("unknown shape admitted", out, err)
		}
	})
	t.Run("ok carries the marshaled value", func(t *testing.T) {
		cursor := strings.Repeat("a", 64)
		out, err := ShapedResult("ChatArchiveListRequest", wire.ChatArchiveListRequest{After: cursor}, nil)
		if err != nil || out == nil || out.Status != "ok" || out.Code != "" || string(out.Data) != `{"after":"`+cursor+`"}` {
			t.Fatal("ok outcome changed", out, err)
		}
		if !json.Valid(out.Data) {
			t.Fatal("data is not JSON")
		}
	})
}
