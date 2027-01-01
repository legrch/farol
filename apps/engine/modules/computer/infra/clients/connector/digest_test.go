package connector

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

func TestDigestRefusesARecordThatJSONCannotEncode(t *testing.T) {
	got, err := digested("record")
	if err != nil || got != digest.Of([]byte(`"record"`)) {
		t.Fatal(got, err)
	}
	var unsupported *json.UnsupportedTypeError
	if got, err = digested(make(chan int)); got != "" || !errors.As(err, &unsupported) {
		t.Fatal(got, err)
	}
}
