package handoff

import (
	"bytes"
	"encoding/json"
	"time"

	kerneldigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
)

// parseClosedReceipt decodes the companion to a clean shutdown receipt. It
// preserves the predecessor marker as evidence rather than synthesizing one.
func parseClosedReceipt(data []byte) (Expected, Identity, error) {
	invalid := func() (Expected, Identity, error) { return Expected{}, Identity{}, ErrQuitInvalid }
	if len(data) == 0 || len(data) > 8192 {
		return invalid()
	}
	fields, err := recordFields(data)
	if err != nil || len(fields) != 7 || !bytes.Equal(bytes.TrimSpace(fields["schema"]), []byte("1")) {
		return invalid()
	}
	readString := func(name string, out *string) bool {
		raw := bytes.TrimSpace(fields[name])
		return len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, out) == nil
	}
	var marker, digest string
	var state, quit Identity
	if !readString("marker", &marker) || !readString("lastQuitSha256", &digest) ||
		!readString("stateDevice", &state.Device) || !readString("stateInode", &state.Inode) ||
		!readString("quitDevice", &quit.Device) || !readString("quitInode", &quit.Inode) ||
		!validIdentity(state) || !validIdentity(quit) || !kerneldigest.Valid(digest) ||
		len(marker) < 2 || len(marker) > 4096 || marker[len(marker)-1] != '\n' || marker[len(marker)-2] == '\n' {
		return invalid()
	}
	m, err := recordFields([]byte(marker))
	if err != nil {
		return invalid()
	}
	var pid int
	var start string
	if json.Unmarshal(m["pid"], &pid) != nil || pid < 2 || pid > 2147483647 ||
		json.Unmarshal(m["processStart"], &start) != nil || !validText(start, 128) || !lease.ValidStart(start) {
		return invalid()
	}
	const layout = "Mon Jan _2 15:04:05 2006"
	when, err := time.Parse(layout, start)
	if err != nil || when.Format(layout) != start {
		return invalid()
	}
	at, _, err := liveMarker([]byte(marker), pid, start)
	if err != nil {
		return invalid()
	}
	return Expected{StateIdentity: state, PID: pid, ProcessStart: start, StartedAt: at, LastQuitSHA256: digest}, quit, nil
}
