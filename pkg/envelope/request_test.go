package envelope

import (
	"reflect"
	"testing"
)

func TestInvalidRequestIsTheClosedRefusal(t *testing.T) {
	out, err := InvalidRequest()
	if err != nil || out == nil || !reflect.DeepEqual(*out, Outcome{
		Status: "refused",
		Code:   "invalid_ingress_request",
	}) {
		t.Fatal("invalid request outcome changed", out, err)
	}
	again, _ := InvalidRequest()
	if again == out {
		t.Fatal("refusal outcome is shared between callers")
	}
}
