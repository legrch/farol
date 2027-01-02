package digest

import (
	"encoding/json"
	"errors"
	"testing"

	digestdomain "github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

func TestDigestRefusesARecordThatJSONCannotEncode(t *testing.T) {
	got, err := digested("record")
	if err != nil || got != digestdomain.Of([]byte(`"record"`)) {
		t.Fatal(got, err)
	}
	var unsupported *json.UnsupportedTypeError
	if got, err = digested(make(chan int)); got != "" || !errors.As(err, &unsupported) {
		t.Fatal(got, err)
	}
}
