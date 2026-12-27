package ipc

import (
	"bytes"
	"testing"
)

func TestRefuseAnswersTheFirstRequestOnly(t *testing.T) {
	var in, out bytes.Buffer
	for _, id := range []string{"1", "2"} {
		if err := WriteFrame(&in, []byte(`{"jsonrpc":"2.0","id":"`+id+`","method":"core.handshake"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := Refuse(&in, &out, "PROFILE_PATH_REFUSED"); err != nil {
		t.Fatal(err)
	}
	reply, err := ReadFrame(&out)
	if err != nil || string(reply) != `{"jsonrpc":"2.0","id":"1","error":{"code":-32001,"message":"PROFILE_PATH_REFUSED"}}` || out.Len() != 0 || in.Len() == 0 {
		t.Fatal(string(reply), err)
	}
	if err := Refuse(&bytes.Buffer{}, &out, "PROFILE_PATH_REFUSED"); err == nil {
		t.Fatal("answered a peer that sent nothing")
	}
}
