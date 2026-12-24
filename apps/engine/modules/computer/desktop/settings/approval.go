package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// This independent boundary projection maps the existing owner-settings approval
// losslessly. It establishes no consent, grant, filesystem identity or live owner;
// only trusted host publication may supply it, and Store revalidates it again.
type approvalInput struct {
	OwnerID       string                 `json:"ownerId"`
	ComputerID    string                 `json:"computerId"`
	Generation    json.Number            `json:"generation"`
	Workspaces    []approvedWorkspace    `json:"workspaces"`
	ExcludedPaths []approvalExclusion    `json:"excludedPaths"`
	Capabilities  []authority.Capability `json:"capabilities"`
	Network       authority.Network      `json:"network"`
	Commands      authority.Commands     `json:"commands"`
	FilePolicy    authority.FilePolicy   `json:"filePolicy,omitempty"`
	ExpiresAt     json.Number            `json:"expiresAt"`
}

type approvedWorkspace struct {
	WorkspaceID  string           `json:"workspaceId"`
	Root         string           `json:"root"`
	Access       authority.Access `json:"access"`
	RootIdentity struct {
		Device string `json:"device"`
		Inode  string `json:"inode"`
	} `json:"rootIdentity"`
	GitMetadata        *approvedGit `json:"gitMetadata,omitempty"`
	GitHistoryApproved bool         `json:"gitHistoryApproved,omitempty"`
	ShellVerified      bool         `json:"shellVerified,omitempty"`
}

type approvedGit struct {
	GitDirectory    string `json:"gitDirectory"`
	CommonDirectory string `json:"commonDirectory"`
}

type approvalExclusion struct {
	WorkspaceID string `json:"workspaceId"`
	Path        string `json:"path"`
}

func invalidApproval() error { return fmt.Errorf("COMPUTER_APPROVAL_INPUT_INVALID") }

func jsonHasNull(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case map[string]any:
		for _, x := range v {
			if jsonHasNull(x) {
				return true
			}
		}
	case []any:
		for _, x := range v {
			if jsonHasNull(x) {
				return true
			}
		}
	}
	return false
}

// declared reports whether every object key of value is exactly a JSON name
// that t declares at that level, and every json.Number field holds a number.
// The decoder alone matches a key in any letter case, so an alias could replace
// the field beside it, and reads a quoted number into a json.Number.
func declared(value any, t reflect.Type) bool {
	if t == reflect.TypeFor[json.Number]() {
		_, number := value.(json.Number)
		return number
	}
	switch t.Kind() {
	case reflect.Pointer:
		return declared(value, t.Elem())
	case reflect.Slice:
		list, ok := value.([]any)
		for _, x := range list {
			ok = ok && declared(x, t.Elem())
		}
		return ok
	case reflect.Struct:
		object, ok := value.(map[string]any)
		names := 0
		for i := range t.NumField() {
			field := t.Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if x, present := object[name]; present {
				names++
				ok = ok && declared(x, field.Type)
			}
		}
		return ok && names == len(object)
	}
	return true
}

func safePositiveInteger(number json.Number) (uint64, error) {
	value, ok := new(big.Rat).SetString(string(number))
	if !ok || !value.IsInt() || value.Sign() <= 0 || value.Num().BitLen() > 53 {
		return 0, invalidApproval()
	}
	n := value.Num().Uint64()
	if n > 9007199254740991 {
		return 0, invalidApproval()
	}
	return n, nil
}

// ParseApproval reads one owner-settings approval of ownerID and computerID.
func ParseApproval(raw json.RawMessage, ownerID, computerID string) (authority.Approval, error) {
	invalid := func() (authority.Approval, error) { return authority.Approval{}, invalidApproval() }
	if len(raw) > 1048576 || ipc.ValidateJSON(raw) != nil || wire.Validate("json", raw) != nil {
		return invalid()
	}
	var shape any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&shape) != nil || jsonHasNull(shape) || !declared(shape, reflect.TypeFor[approvalInput]()) {
		return invalid()
	}
	decoder = json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var input approvalInput
	if decoder.Decode(&input) != nil {
		return invalid()
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return invalid()
	}
	if input.OwnerID != ownerID || input.ComputerID != computerID || !desktop.ValidID(input.OwnerID) || !desktop.ValidID(input.ComputerID) || len(input.Workspaces) > 32 || len(input.ExcludedPaths) > 32 || len(input.Capabilities) > 6 {
		return invalid()
	}
	// Empty access is explicit owner intent. Omitted arrays must not make an
	// incomplete publication look like a valid connection-only approval.
	if len(input.Workspaces) == 0 && (input.Workspaces == nil || input.ExcludedPaths == nil || input.Capabilities == nil || len(input.ExcludedPaths) != 0 || len(input.Capabilities) != 0 || input.Network != authority.NoNetwork || input.Commands != authority.NoCommands) {
		return invalid()
	}
	if len(input.Workspaces) != 0 && len(input.Capabilities) == 0 {
		return invalid()
	}
	generation, e := safePositiveInteger(input.Generation)
	if e != nil {
		return invalid()
	}
	expiry, e := safePositiveInteger(input.ExpiresAt)
	if e != nil {
		return invalid()
	}
	if !input.FilePolicy.Valid() {
		return invalid()
	}
	output := authority.Approval{OwnerID: ownerID, ComputerID: computerID, Generation: generation, Capabilities: append([]authority.Capability(nil), input.Capabilities...), Network: input.Network, Commands: input.Commands, FilePolicy: input.FilePolicy, ExpiresAt: time.UnixMilli(int64(expiry)).UTC()}
	if input.Network != authority.NoNetwork && input.Network != authority.ApprovedNetwork {
		return invalid()
	}
	if input.Commands != authority.NoCommands && input.Commands != authority.VerificationCommands && input.Commands != authority.WorkspaceCommands {
		return invalid()
	}
	capabilities := make(map[authority.Capability]bool)
	for _, capability := range input.Capabilities {
		switch capability {
		case authority.List, authority.Read, authority.Search, authority.Verify, authority.Write, authority.Shell:
		default:
			return invalid()
		}
		if capabilities[capability] {
			return invalid()
		}
		capabilities[capability] = true
	}
	workspaces := make(map[string]bool)
	for _, w := range input.Workspaces {
		if !desktop.ValidID(w.WorkspaceID) || workspaces[w.WorkspaceID] || (w.Access != authority.ReadAccess && w.Access != authority.WriteAccess) {
			return invalid()
		}
		workspaces[w.WorkspaceID] = true
		for _, id := range []string{w.RootIdentity.Device, w.RootIdentity.Inode} {
			if desktop.ValidateValue("decimal", id) != nil || id == "0" {
				return invalid()
			}
			if _, e := strconv.ParseUint(id, 10, 64); e != nil {
				return invalid()
			}
		}
		workspace := authority.ApprovedWorkspace{WorkspaceID: w.WorkspaceID, Root: w.Root, Access: w.Access, RootIdentity: authority.RootIdentity{Device: w.RootIdentity.Device, Inode: w.RootIdentity.Inode}, GitHistoryApproved: w.GitHistoryApproved, ShellVerified: w.ShellVerified}
		if w.GitMetadata != nil {
			workspace.GitMetadata = &authority.GitMetadata{GitDirectory: w.GitMetadata.GitDirectory, CommonDirectory: w.GitMetadata.CommonDirectory}
		}
		output.Workspaces = append(output.Workspaces, workspace)
	}
	exclusions := make(map[string]bool)
	for _, x := range input.ExcludedPaths {
		key := x.WorkspaceID + "\x00" + x.Path
		if !workspaces[x.WorkspaceID] || exclusions[key] {
			return invalid()
		}
		exclusions[key] = true
		output.ExcludedPaths = append(output.ExcludedPaths, authority.Exclusion{WorkspaceID: x.WorkspaceID, Path: x.Path, RestrictionSource: authority.ComputerApprovalSource})
	}
	return output, nil
}
