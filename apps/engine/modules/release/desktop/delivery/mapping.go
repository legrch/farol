package delivery

import (
	"encoding/json"
	"path"
	"strconv"
	"strings"
	"unicode"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// rootName is the only name an update root has, so that a mistaken path is never
// cleaned.
const rootName = "installed-updates"

func rooted(root string) bool { return clean(root) && path.Base(root) == rootName }

func clean(name string) bool { return path.IsAbs(name) && path.Clean(name) == name }

func decode(shape string, raw []byte, value any) bool {
	return ipc.ValidateJSON(raw) == nil && wire.Validate(shape, raw) == nil && json.Unmarshal(raw, value) == nil
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func some[T comparable](value T) *T {
	var none T
	if value == none {
		return nil
	}
	return &value
}

func imageOf(i wire.ReleaseDeliveryImage) delivery.Image {
	return delivery.Image{Extractor: i.Extractor, Verifier: i.Verifier, Node: i.Node, App: text(i.App), Digest: text(i.Digest), Slot: text(i.Slot)}
}

func foundOf(candidate *selection.Candidate) (wire.ReleaseDeliveryFound, error) {
	if candidate == nil {
		return wire.ReleaseDeliveryFound{}, nil
	}
	manifest, err := json.Marshal(candidate.Manifest)
	return wire.ReleaseDeliveryFound{Manifest: manifest, Notes: some(candidate.Notes)}, err
}

func settledOf(settled *owner.SettleResult) wire.ReleaseDeliverySettled {
	return wire.ReleaseDeliverySettled{
		Outcome: string(settled.Outcome), Phase: some(settled.Phase), DeclinedBuildId: some(settled.Declined),
		Handle: some(settled.Handle), DownloadId: some(settled.ID), Record: some(settled.Record), Manifest: settled.Manifest, Notes: some(settled.Notes), BlockedBy: some(string(settled.BlockedBy)),
	}
}

// What a sweep kept is for the log alone, so a long list or line is cut
// to what the wire takes, and a control character in a name is left out.
const keptLines, keptBytes = 32, 256

func sweptOf(swept *sweep.NextResult) wire.ReleaseDeliverySwept {
	out := wire.ReleaseDeliverySwept{More: swept.More, Digest: swept.Digest, Kept: []string{}}
	for _, line := range swept.Kept[:min(len(swept.Kept), keptLines)] {
		line = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, line)
		out.Kept = append(out.Kept, strings.ToValidUTF8(line[:min(len(line), keptBytes)], ""))
	}
	return out
}

func decimal(value int64) *string {
	text := strconv.FormatInt(value, 10)
	return &text
}

func answered(value any) (*envelope.Outcome, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return &envelope.Outcome{Status: "ok", Data: data}, nil
}
