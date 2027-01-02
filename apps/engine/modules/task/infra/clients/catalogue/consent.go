package catalogue

import (
	"encoding/json"
	"strconv"

	"github.com/legrch/farol/pkg/fields"
)

// Consent identifies a server request for an owner decision.
func Consent(method string) bool {
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval", "item/tool/requestUserInput", "mcpServer/elicitation/request", "execCommandApproval", "applyPatchApproval":
		return true
	}
	return false
}

// RPCID accepts a bounded text ID or an exact integer ID.
func RPCID(raw json.RawMessage) bool {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return fields.Token(s, 128)
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	return err == nil && n >= -9007199254740991 && n <= 9007199254740991
}
