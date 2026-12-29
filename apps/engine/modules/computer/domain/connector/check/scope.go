// Package check binds an explicit connection check to one request, endpoint and prompt.
package check

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

type Mode string

const (
	Bootstrap Mode = "bootstrap"
	Status    Mode = "status"
)

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")
var identity = regexp.MustCompile("^[A-Za-z0-9._:/-]{1,120}$")

// Scope is selected exactly once by the Go owner after trusted host preflight.
// It cannot be inferred from a prior attachment or changed after dispatch.
type Scope struct {
	Mode                Mode   `json:"mode"`
	ScopeDigest         string `json:"scopeDigest"`
	BuildID             string `json:"buildId"`
	BackendGeneration   string `json:"backendGeneration"`
	RuntimeID           string `json:"runtimeId"`
	ConnectorGeneration string `json:"connectorGeneration"`
	ComputerGeneration  string `json:"computerGeneration"`
	TunnelID            string `json:"tunnelId"`
	AppName             string `json:"appName"`
	WorkspaceID         string `json:"workspaceId"`
	ChallengeDigest     string `json:"challengeDigest"`
	Challenge           string `json:"challenge,omitempty"`
	AttachmentDigest    string `json:"attachmentDigest"`
	CheckID             string `json:"checkId"`
	Model               string `json:"model"`
	PromptDigest        string `json:"promptDigest"`
	// Older retained attempts may lack this field. They remain observation-only;
	// a new preparation and every new Send require the exact document digest.
	DocumentDigest string `json:"documentDigest,omitempty"`
}

// ValidOperationID admits the UUID of an operation or a status check.
func ValidOperationID(value string) bool { return uuid.MatchString(value) }

// ValidIdentity admits one route or endpoint identifier.
func ValidIdentity(value string) bool { return identity.MatchString(value) }

func ValidScope(s Scope) bool {
	if (s.Mode != Bootstrap && s.Mode != Status) ||
		!digest.Valid(s.ScopeDigest) || !digest.Valid(s.BuildID) ||
		!ValidIdentity(s.BackendGeneration) || !ValidIdentity(s.RuntimeID) ||
		!ValidIdentity(s.ConnectorGeneration) || !ValidIdentity(s.ComputerGeneration) ||
		!ValidIdentity(s.TunnelID) || s.AppName == "" ||
		len(s.AppName) > 120 || strings.ContainsAny(s.AppName, "\n\r\t") ||
		s.Model != "temporary-instant" ||
		!digest.Valid(s.ChallengeDigest) || !digest.Valid(s.PromptDigest) {
		return false
	}
	if s.DocumentDigest != "" && !digest.Valid(s.DocumentDigest) {
		return false
	}
	if s.WorkspaceID != "" && !ValidIdentity(s.WorkspaceID) {
		return false
	}
	if s.Mode == Status {
		return ValidOperationID(s.CheckID) && digest.Valid(s.AttachmentDigest) && s.Challenge == ""
	}
	if s.CheckID != "" || s.AttachmentDigest != "" ||
		len(s.Challenge) == 0 || len(s.Challenge) > 160 {
		return false
	}
	for _, r := range s.Challenge {
		if r < 33 || r > 126 {
			return false
		}
	}
	h := sha256.Sum256([]byte(s.Challenge))
	return hex.EncodeToString(h[:]) == s.ChallengeDigest
}

// SameEndpoint reports that the scope names the endpoint of binding by its
// build, backend generation, runtime and connector generation. The profile
// is not part of a check scope.
func (s Scope) SameEndpoint(b wire.Binding) bool {
	return s.BuildID == b.BuildID && s.BackendGeneration == b.BackendGeneration &&
		s.RuntimeID == b.RuntimeID && s.ConnectorGeneration == b.ConnectorGeneration
}
