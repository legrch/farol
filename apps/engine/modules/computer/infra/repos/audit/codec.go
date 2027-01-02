package audit

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func decodeLabels(data []byte) []audit.Label {
	var index map[string]json.RawMessage
	if json.Unmarshal(data, &index) != nil {
		return nil
	}
	ids := make([]string, 0, len(index))
	for id := range index {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var labels []audit.Label
	for _, id := range ids {
		if label, ok := audit.StoredLabel(id, index[id]); ok && len(labels) < audit.LabelCount {
			labels = append(labels, label)
		}
	}
	return labels
}

// position is the place a JavaScript object gives a key that is an array index.
func position(key string) (uint64, bool) {
	value, err := strconv.ParseUint(key, 10, 32)
	return value, err == nil && value < 1<<32-1 && strconv.FormatUint(value, 10) == key
}

// encodeLabels writes the index in the key order the existing file has: index
// keys ascending, then the others as given, a repeated key holding its last
// label.
func encodeLabels(labels []audit.Label) []byte {
	values := map[string]string{}
	var keys []string
	for _, label := range labels {
		if _, seen := values[label.WorkspaceID]; !seen {
			keys = append(keys, label.WorkspaceID)
		}
		values[label.WorkspaceID] = label.Label
	}
	slices.SortStableFunc(keys, func(a, b string) int {
		x, first := position(a)
		y, second := position(b)
		switch {
		case first && second:
			return int(int64(x) - int64(y))
		case first:
			return -1
		case second:
			return 1
		}
		return 0
	})
	var out bytes.Buffer
	out.WriteByte('{')
	for n, key := range keys {
		if n > 0 {
			out.WriteByte(',')
		}
		out.Write(fields.Marshal(key))
		out.WriteByte(':')
		out.Write(fields.Marshal(values[key]))
	}
	out.WriteByte('}')
	return out.Bytes()
}
