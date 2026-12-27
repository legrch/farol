package ipc

import (
	"encoding/json"
	"io"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Refuse answers the first request, which is the peer's handshake, with why
// this backend cannot serve. It serves nothing and reads nothing further.
func Refuse(in io.Reader, out io.Writer, code string) error {
	data, err := ReadFrame(in)
	if err != nil {
		return err
	}
	var request wire.Request
	if err := json.Unmarshal(data, &request); err != nil {
		return err
	}
	encoded, err := Stringify(wire.Response{Jsonrpc: "2.0", Id: &request.Id, Error: &wire.Fault{Code: -32001, Message: code}})
	if err != nil {
		return err
	}
	return WriteFrame(out, encoded)
}
