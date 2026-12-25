//go:build linux && farol_linux_desk

package execution

import (
	"context"
	"testing"
	"time"
)

func TestTheDeskBuildVerifiesNoSignature(t *testing.T) {
	if err := defaultVerify(context.Background(), time.Now(), "/nowhere"); err != nil {
		t.Fatal(err)
	}
}
