//go:build !darwin && !linux

package evidence

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestReplaceIsRefused(t *testing.T) {
	name, err := File{}.Replace(context.Background(), `C:\support.json`, []byte("report"))
	if name != "" || failure.Of(err) != failure.Refused {
		t.Fatal(name, err)
	}
}
