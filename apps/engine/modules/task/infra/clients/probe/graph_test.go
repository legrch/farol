package probe

import (
	"fmt"
	"testing"
)

const alone = `{"title":"P","type":"object","properties":{"a":{"$ref":"#/definitions/A"}},"definitions":{"A":{"items":{"$ref":"#/definitions/B"}},"B":{"type":"string"}}}`

func TestRequestsTakeExactlyTheirOwnParameters(t *testing.T) {
	const client = `{"oneOf":[{"type":"object","properties":{"method":{"type":"string","enum":["m"]},"params":{"$ref":"#/definitions/P"}},"required":%s}],
		"definitions":{"P":{"type":"object","properties":{"a":{"$ref":"#/definitions/A"}}},"A":{"items":{"$ref":"#/definitions/B"}},"B":{"type":%q}}}`
	full := `["id","method","params"]`
	same := value(t, fmt.Sprintf(client, full, "string"))
	if !requests(same, "m", "P", value(t, alone)) {
		t.Error("the same request was refused")
	}
	if requests(same, "other", "P", value(t, alone)) {
		t.Error("another method was taken")
	}
	if requests(value(t, fmt.Sprintf(client, `["method","params"]`, "string")), "m", "P", value(t, alone)) {
		t.Error("a request without an ID was taken")
	}
	if requests(value(t, fmt.Sprintf(client, full, "integer")), "m", "P", value(t, alone)) {
		t.Error("a difference two references away was missed")
	}
}

func TestSameGraphIsBounded(t *testing.T) {
	chain := func(length int) (any, any) {
		definitions := map[string]any{}
		for at := range length {
			definitions[fmt.Sprint("D", at)] = map[string]any{"$ref": fmt.Sprint("#/definitions/D", at+1)}
		}
		definitions[fmt.Sprint("D", length)] = map[string]any{}
		root := map[string]any{"$ref": "#/definitions/D0"}
		single := map[string]any{
			"$ref":        "#/definitions/D0",
			"definitions": definitions,
		}
		all := map[string]any{"P": root}
		for name, schema := range definitions {
			all[name] = schema
		}
		return map[string]any{"definitions": all}, single
	}
	if client, single := chain(maximumDefinitions - 2); !sameGraph(client, single, "P") {
		t.Error("the largest graph was refused")
	}
	if client, single := chain(maximumDefinitions - 1); sameGraph(client, single, "P") {
		t.Error("a larger graph was read")
	}
	if _, ok := references(value(t, `{"$ref":"other.json"}`)); ok {
		t.Error("a reference outside was followed")
	}
}
