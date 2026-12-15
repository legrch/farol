package install

import (
	"context"
	"reflect"
	"testing"
)

func TestSignatureChecks(t *testing.T) {
	want := [][]string{
		{"--verify", "--strict", "/x/Farol.app/Contents/Resources/app/farol-backend"},
		{"--verify", "--strict", "--ignore-resources", "/x/Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron"},
	}
	if got := signatureChecks("/x/Farol.app"); !reflect.DeepEqual(got, want) {
		t.Fatalf("checks = %q", got)
	}
}

// A canceled context refuses before codesign starts, so nothing runs here.
func TestSignaturesRefuseWithoutProcessWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (Files{}).Signatures(ctx, t.TempDir()); code(err) != "INSTALL_SIGNATURE_INVALID" {
		t.Fatalf("signatures: %v", err)
	}
}
