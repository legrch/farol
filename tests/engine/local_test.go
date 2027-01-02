//go:build darwin || linux

package engine

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestLocalClaudeWithAnEmptyHome(t *testing.T) {
	home := t.TempDir()
	cmd := exec.CommandContext(t.Context(), binary, "computer-mcp", "--local", "claude")
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
	cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n")
	var out, diagnostics bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	err := cmd.Run()
	const want = `{"jsonrpc":"2.0","id":1,"error":{"code":-32002,"message":"Farol is unavailable. Open Farol and allow Claude in Settings → Claude.","data":{"code":"CLAUDE_LAUNCH_UNAVAILABLE"}}}` + "\n"
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || out.String() != want || diagnostics.Len() != 0 {
		t.Fatalf("exit %v, stdout %q, stderr %q", err, out.String(), diagnostics.String())
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}
