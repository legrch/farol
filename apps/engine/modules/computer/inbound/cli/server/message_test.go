package server

import "testing"

func TestLinesAreTakenApart(t *testing.T) {
	for line, wanted := range map[string]kind{
		"":                  nothing,
		"nonsense":          nothing,
		`{"jsonrpc":"2.0"`:  nothing,
		"\ufeff{}":          nothing,
		`[]`:                foreign,
		`null`:              foreign,
		`5`:                 foreign,
		`{}`:                foreign,
		`{"jsonrpc":"2.0"}`: foreign,
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`:                                                                      foreign,
		`{"jsonrpc":"1.0","id":1,"method":"ping"}`:                                                                        foreign,
		`{"jsonrpc":"2.0","id":1,"method":"ping","more":1}`:                                                               foreign,
		`{"jsonrpc":"2.0","id":null,"method":"ping"}`:                                                                     foreign,
		`{"jsonrpc":"2.0","id":1,"method":5}`:                                                                             foreign,
		`{"jsonrpc":"2.0","id":1,"method":"ping","params":[]}`:                                                            foreign,
		`{"jsonrpc":"2.0","id":1,"method":"ping","params":null}`:                                                          foreign,
		`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":5}}`:                                                   foreign,
		`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":{"progressToken":1.5}}}`:                               foreign,
		`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":{"io.modelcontextprotocol/related-task":{}}}}`:         foreign,
		`{"jsonrpc":"2.0","result":{}}`:                                                                                   foreign,
		`{"jsonrpc":"2.0","id":1,"error":{"code":1.5,"message":"m"}}`:                                                     foreign,
		`{"id":1,"method":"ping","jsonrpc":"2.0"}`:                                                                        request,
		`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":{"progressToken":"a"}}}` + "\r":                        request,
		`{"jsonrpc":"2.0","method":"ping"}`:                                                                               notification,
		`{"jsonrpc":"2.0","id":1,"result":{}}`:                                                                            response,
		`{"jsonrpc":"2.0","error":{"code":1,"message":"m"}}`:                                                              response,
		`{"jsonrpc":"2.0","id":1,"method":"x","params":{"_meta":{"io.modelcontextprotocol/related-task":{"taskId":""}}}}`: request,
	} {
		if got := read([]byte(line)); got.kind != wanted {
			t.Errorf("%q is %d, not %d", line, got.kind, wanted)
		}
	}
}

func TestAMessageCarriesItsParams(t *testing.T) {
	got := read([]byte(`{"jsonrpc":"2.0","id":"\u0061","method":"tools\/call","params":{"name":"n","_meta":{"k":1}}}`))
	if got.id != `"a"` || got.method != "tools/call" || string(got.params["name"]) != `"n"` || string(got.meta["k"]) != "1" {
		t.Fatal(got)
	}
	if got = read([]byte("{\"jsonrpc\":\"2.0\",\"id\":\"\xff\",\"method\":\"ping\"}")); got.id != "\"\ufffd\"" {
		t.Fatal(got.id)
	}
}
