// Package input decodes the bounded existing installed-helper JSON input.
// It owns structure and encoding only; Release app owns semantic validation.
package input

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"io"
	"reflect"
	"strconv"
	"unicode/utf8"
)

type JSONDecoder struct{}

var _ client.HelperInputDecoder = JSONDecoder{}
var errInput = errors.New("input")

func (JSONDecoder) Decode(input []byte) (release.HelperRequest, error) {
	var r release.HelperRequest
	if len(input) < 1 || len(input) > 8192 || !utf8.Valid(input) || !safeEscapes(input) {
		return r, errInput
	}
	m, ok := object(input,
		[]string{"schema", "action", "home", "operationId", "source", "target", "drain", "pid", "processStart", "waitSeconds", "relaunch"},
		[]string{"installLocation", "predecessor", "leaseIdentity", "relaunchPresentation", "stagedIdentity"})
	if !ok || !texts(m, map[string]*string{"schema": &r.Schema, "action": &r.Action, "home": &r.Home, "operationId": &r.OperationID, "processStart": &r.ProcessStart}) ||
		!build(m["source"], &r.Source) || !build(m["target"], &r.Target) || !drain(m["drain"], &r.Drain) {
		return release.HelperRequest{}, errInput
	}
	var err error
	r.PID, err = strconv.ParseInt(string(bytes.TrimSpace(m["pid"])), 10, 64)
	if err != nil {
		return release.HelperRequest{}, errInput
	}
	r.WaitSeconds, err = strconv.Atoi(string(bytes.TrimSpace(m["waitSeconds"])))
	if err != nil {
		return release.HelperRequest{}, errInput
	}
	switch string(bytes.TrimSpace(m["relaunch"])) {
	case "true":
		r.Relaunch = true
	case "false":
	default:
		return release.HelperRequest{}, errInput
	}
	if raw, present := m["installLocation"]; present {
		var v string
		if !text(raw, &v) {
			return release.HelperRequest{}, errInput
		}
		r.InstallLocation = &v
	}
	if raw, present := m["relaunchPresentation"]; present {
		var v string
		if !text(raw, &v) {
			return release.HelperRequest{}, errInput
		}
		r.RelaunchPresentation = &v
	}
	if raw, present := m["predecessor"]; present {
		v := new(release.HelperPredecessor)
		p, ok := object(raw, []string{"kind", "startedAt", "lastQuitSha256", "stateIdentity"}, nil)
		if !ok || !texts(p, map[string]*string{"kind": &v.Kind, "startedAt": &v.StartedAt, "lastQuitSha256": &v.LastQuitSHA256}) || !identity(p["stateIdentity"], &v.StateIdentity) {
			return release.HelperRequest{}, errInput
		}
		r.Predecessor = v
	}
	if raw, present := m["stagedIdentity"]; present {
		fields, ok := object(raw, []string{"device", "inode", "birthtimeNs"}, nil)
		if !ok || !texts(fields, map[string]*string{"device": &r.StagedIdentity.Device, "inode": &r.StagedIdentity.Inode, "birthtimeNs": &r.StagedBirth}) || r.StagedIdentity == (release.HelperIdentity{}) {
			return release.HelperRequest{}, errInput
		}
	}
	if raw, present := m["leaseIdentity"]; present {
		v := new(release.HelperIdentity)
		if !identity(raw, v) {
			return release.HelperRequest{}, errInput
		}
		r.LeaseIdentity = v
	}
	return r, nil
}

// EncodeClosed emits the existing helper wire shape for a supervised closed apply.
// A decode-and-compare check prevents encoding/json from silently changing data.
func EncodeClosed(r release.HelperRequest) ([]byte, error) {
	if r.Action != "apply" || r.Relaunch || r.RelaunchPresentation != nil ||
		r.InstallLocation == nil || r.Predecessor == nil || r.LeaseIdentity == nil ||
		r.StagedIdentity == (release.HelperIdentity{}) || r.StagedBirth == "" {
		return nil, errInput
	}
	identityValue := func(v release.HelperIdentity) map[string]string {
		return map[string]string{"device": v.Device, "inode": v.Inode}
	}
	buildValue := func(v release.HelperBuild) map[string]string {
		return map[string]string{"digest": v.Digest, "version": v.Version, "buildId": v.BuildID}
	}
	wire := map[string]any{
		"schema": r.Schema, "action": r.Action, "home": r.Home, "operationId": r.OperationID,
		"source": buildValue(r.Source), "target": buildValue(r.Target),
		"drain": map[string]string{"status": r.Drain.Status, "acceptedSource": r.Drain.AcceptedSource, "acceptedTarget": r.Drain.AcceptedTarget},
		"pid":   r.PID, "processStart": r.ProcessStart, "waitSeconds": r.WaitSeconds, "relaunch": r.Relaunch,
		"installLocation": *r.InstallLocation,
		"predecessor":     map[string]any{"kind": r.Predecessor.Kind, "startedAt": r.Predecessor.StartedAt, "lastQuitSha256": r.Predecessor.LastQuitSHA256, "stateIdentity": identityValue(r.Predecessor.StateIdentity)},
		"leaseIdentity":   identityValue(*r.LeaseIdentity),
		"stagedIdentity":  map[string]string{"device": r.StagedIdentity.Device, "inode": r.StagedIdentity.Inode, "birthtimeNs": r.StagedBirth},
	}
	raw, err := json.Marshal(wire)
	if err != nil {
		return nil, errInput
	}
	decoded, err := (JSONDecoder{}).Decode(raw)
	if err != nil || !reflect.DeepEqual(decoded, r) {
		return nil, errInput
	}
	return raw, nil
}

type wireBuild struct {
	Digest  string `json:"digest"`
	Version string `json:"version"`
	BuildID string `json:"buildId"`
}

// liveRequest keeps the member order that the desktop has always written.
type liveRequest struct {
	Schema         string `json:"schema"`
	StagedIdentity struct {
		Device string `json:"device"`
		Inode  string `json:"inode"`
		Birth  string `json:"birthtimeNs"`
	} `json:"stagedIdentity"`
	RelaunchPresentation *string   `json:"relaunchPresentation,omitempty"`
	InstallLocation      string    `json:"installLocation"`
	OperationID          string    `json:"operationId"`
	Source               wireBuild `json:"source"`
	Target               wireBuild `json:"target"`
	Drain                struct {
		Status         string `json:"status"`
		AcceptedSource string `json:"acceptedSource"`
		AcceptedTarget string `json:"acceptedTarget"`
	} `json:"drain"`
	PID          int64  `json:"pid"`
	ProcessStart string `json:"processStart"`
	WaitSeconds  int    `json:"waitSeconds"`
	Relaunch     bool   `json:"relaunch"`
	Action       string `json:"action"`
	Home         string `json:"home"`
}

// EncodeLive emits the existing helper wire shape for an apply that a running
// desktop asks for, byte for byte as the desktop wrote it. The same
// decode-and-compare check as in EncodeClosed guards the values.
func EncodeLive(r release.HelperRequest) ([]byte, error) {
	if r.Action != "apply" || r.InstallLocation == nil || r.Predecessor != nil || r.LeaseIdentity != nil ||
		r.RelaunchPresentation != nil && !r.Relaunch ||
		r.StagedIdentity == (release.HelperIdentity{}) || r.StagedBirth == "" {
		return nil, errInput
	}
	w := liveRequest{
		Schema: r.Schema, RelaunchPresentation: r.RelaunchPresentation, InstallLocation: *r.InstallLocation, OperationID: r.OperationID,
		Source: wireBuild(r.Source), Target: wireBuild(r.Target), PID: r.PID, ProcessStart: r.ProcessStart,
		WaitSeconds: r.WaitSeconds, Relaunch: r.Relaunch, Action: r.Action, Home: r.Home,
	}
	w.StagedIdentity.Device, w.StagedIdentity.Inode, w.StagedIdentity.Birth = r.StagedIdentity.Device, r.StagedIdentity.Inode, r.StagedBirth
	w.Drain.Status, w.Drain.AcceptedSource, w.Drain.AcceptedTarget = r.Drain.Status, r.Drain.AcceptedSource, r.Drain.AcceptedTarget
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	if e.Encode(w) != nil {
		return nil, errInput
	}
	raw := bytes.TrimSuffix(out.Bytes(), []byte("\n"))
	decoded, err := (JSONDecoder{}).Decode(raw)
	if err != nil || !reflect.DeepEqual(decoded, r) {
		return nil, errInput
	}
	return raw, nil
}

// Every object has a closed key set. Token keys are decoded before duplicate
// checks, so a key and its escaped spelling cannot overwrite one another.
func object(raw []byte, required, optional []string) (map[string]json.RawMessage, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return nil, false
	}
	allowed := make(map[string]bool, len(required)+len(optional))
	for _, key := range required {
		allowed[key] = true
	}
	for _, key := range optional {
		allowed[key] = true
	}
	m := make(map[string]json.RawMessage, len(allowed))
	for d.More() {
		t, err = d.Token()
		if err != nil {
			return nil, false
		}
		key, ok := t.(string)
		if !ok || !allowed[key] {
			return nil, false
		}
		if _, duplicate := m[key]; duplicate {
			return nil, false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, false
		}
		m[key] = value
	}
	if t, err = d.Token(); err != nil || t != json.Delim('}') {
		return nil, false
	}
	var extra json.RawMessage
	if d.Decode(&extra) != io.EOF {
		return nil, false
	}
	for _, key := range required {
		if _, present := m[key]; !present {
			return nil, false
		}
	}
	return m, true
}

func text(raw []byte, out *string) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) >= 2 && raw[0] == '"' && json.Unmarshal(raw, out) == nil
}

func texts(m map[string]json.RawMessage, fields map[string]*string) bool {
	for key, out := range fields {
		if !text(m[key], out) {
			return false
		}
	}
	return true
}

func build(raw []byte, out *release.HelperBuild) bool {
	m, ok := object(raw, []string{"digest", "version", "buildId"}, nil)
	return ok && texts(m, map[string]*string{"digest": &out.Digest, "version": &out.Version, "buildId": &out.BuildID})
}

func drain(raw []byte, out *release.HelperDrain) bool {
	m, ok := object(raw, []string{"status", "acceptedSource", "acceptedTarget"}, nil)
	return ok && texts(m, map[string]*string{"status": &out.Status, "acceptedSource": &out.AcceptedSource, "acceptedTarget": &out.AcceptedTarget})
}

func identity(raw []byte, out *release.HelperIdentity) bool {
	m, ok := object(raw, []string{"device", "inode"}, nil)
	return ok && texts(m, map[string]*string{"device": &out.Device, "inode": &out.Inode})
}

// encoding/json replaces unpaired UTF-16 escapes. Reject them before decoding
// either values or keys; paired escapes and literal Unicode remain valid.
func safeEscapes(raw []byte) bool {
	inside := false
	for i := 0; i < len(raw); i++ {
		if raw[i] == '"' {
			inside = !inside
		}
		if !inside || raw[i] != '\\' || i+1 >= len(raw) {
			continue
		}
		if raw[i+1] != 'u' {
			i++
			continue
		}
		if i+6 > len(raw) {
			return false
		}
		n, err := strconv.ParseUint(string(raw[i+2:i+6]), 16, 16)
		if err != nil {
			return false
		}
		if n >= 0xd800 && n <= 0xdbff {
			if i+12 > len(raw) || raw[i+6] != '\\' || raw[i+7] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[i+8:i+12]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 11
		} else {
			if n >= 0xdc00 && n <= 0xdfff {
				return false
			}
			i += 5
		}
	}
	return true
}
