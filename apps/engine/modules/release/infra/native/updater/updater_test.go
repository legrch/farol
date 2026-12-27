//go:build darwin || linux

package updater

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The rows of tests/fixtures/closed-update-parity.json that leave an update
// record behind, against the real vacancy check over disposable directories.
// The delivery package's parity test doubles this check. No installed slot or
// profile is opened, and this is not native macOS evidence.
func TestClosedUpdateParityRecordsRefuseVacancy(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/closed-update-parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Rows []struct {
			ID   string
			Seed []string
		}
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	seeded := 0
	for _, row := range table.Rows {
		if len(row.Seed) == 0 {
			continue
		}
		seeded++
		t.Run(row.ID, func(t *testing.T) {
			state, update, applications := vacantDirectories(t)
			if err := checkVacant(context.Background(), state, update, applications); err != nil {
				t.Fatal(err)
			}
			for _, name := range row.Seed {
				if err := os.WriteFile(filepath.Join(update.Name(), name), []byte("original"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if checkVacant(context.Background(), state, update, applications) == nil {
				t.Fatal("record accepted")
			}
			for _, name := range row.Seed {
				if data, err := os.ReadFile(filepath.Join(update.Name(), name)); err != nil || string(data) != "original" {
					t.Fatal("record changed", err)
				}
			}
		})
	}
	if seeded != 5 {
		t.Fatal("rows with a record left behind", seeded)
	}
}
