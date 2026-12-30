//go:build !darwin && !linux

package mutation

import (
	"context"
	"errors"
	"testing"
)

func TestUnsupportedHistoryRefusesFreshAdmission(t *testing.T) {
	var r Repository
	if unknown, err := r.freshHistory(context.Background(), SettledSelection{}); unknown || !errors.Is(err, errProcessSafetyUnconfirmed) {
		t.Fatalf("unsupported history returned %v, %v", unknown, err)
	}
}
