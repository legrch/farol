//go:build darwin || linux

package sweep

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
)

func TestARecordOfAnUpdateThatIsOpenKeepsEverything(t *testing.T) {
	build := `{"digest":"` + running + `","version":"1","buildId":"` + runs + `"}`
	operation := `{"operationId":"` + one + `","source":` + build + `,"target":` + build + `}`
	ready := func(operation, more string) string {
		return `{"schema":"farol.ready-update/1","handle":"/h","manifest":{},"operation":` + operation + more + `}`
	}
	for name, test := range map[string]struct {
		file, text string
		goes       bool
	}{
		"a restore":          {"installed-updates/restore-pending.json", "", false},
		"a download":         {"installed-updates/download-pending.json", "", false},
		"a cleanup":          {"installed-updates/package-cleanup-pending.json", "", false},
		"a replacement":      {"farol-state/installed-replacement.pending", "", false},
		"a ready update":     {"installed-updates/ready.json", ready("null", ""), true},
		"an operation":       {"installed-updates/ready.json", ready(operation, ""), false},
		"a preparation":      {"installed-updates/ready.json", ready("null", `,"preparation":`+operation), false},
		"an unreadable one":  {"installed-updates/ready.json", "{", false},
		"another file there": {"installed-updates/other.json", "{", true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.operation(one, "previous.app")
			h.write(test.file, test.text)
			h.start(running)
			if test.goes {
				h.wantImages()
			} else {
				h.wantImages(one + "/previous.app")
			}
		})
	}
}

func TestASavedConfigurationKeepsWhatItNames(t *testing.T) {
	image := filepath.Join(sweep.Captures, earlier)
	for name, save := range map[string]func(*home){
		"the settings":        func(h *home) { h.write("farol-state/config.json", h.at(image)) },
		"a profile":           func(h *home) { h.write("farol-state/secure-mcp-connector/profiles/a/farol.yaml", h.at(image)) },
		"that of Codex":       func(h *home) { h.write("../.codex/config.toml", h.at(image)) },
		"a linked Codex file": func(h *home) { h.linked(h.at(image)) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.capture(earlier, "old")
			h.operation(one, "previous.app")
			save(h)
			if kept := h.start(running); len(kept) != 1 || kept[0] != sweep.Root+"/"+image+": in use" {
				t.Error(kept)
			}
			h.wantImages(image)
		})
	}
}

func (h *home) linked(text string) {
	h.Helper()
	h.write("../dotfiles/codex.toml", text)
	h.check(os.MkdirAll(filepath.Dir(h.codex), 0o700))
	h.check(os.Symlink(filepath.Join(h.profile, "../dotfiles/codex.toml"), h.codex))
}

func TestAConfigurationThatCannotBeReadKeepsEverything(t *testing.T) {
	const connector = "farol-state/secure-mcp-connector"
	for name, spoil := range map[string]func(*home){
		"no state":             func(h *home) { h.check(os.RemoveAll(filepath.Join(h.profile, "farol-state"))) },
		"no settings":          func(h *home) { h.check(os.Remove(filepath.Join(h.profile, "farol-state/config.json"))) },
		"a linked profile":     func(h *home) { h.write(connector+"/profiles/a", ""); h.link(connector + "/profiles/b") },
		"a Codex link to none": func(h *home) { h.link("../.codex/config.toml") },
		"a Codex folder lost":  func(h *home) { h.link("../.codex") },
		"a connector lost":     func(h *home) { h.link(connector) },
		"profiles gone":        func(h *home) { h.write(connector+"/client.lock", "") },
		"profiles gone, state": func(h *home) { h.write(connector+"/state/a", "") },
		"profiles gone, run":   func(h *home) { h.write(connector+"/runtime/a", "") },
		"a file that is large": func(h *home) { h.write(connector+"/profiles/a", strings.Repeat("a", configurationBytes+1)) },
		"a profile not allowed": func(h *home) {
			h.write(connector+"/profiles/a", "")
			h.check(os.Chmod(filepath.Join(h.profile, connector, "profiles/a"), 0))
		},
		"too many files": func(h *home) {
			for n := range configurationFiles {
				h.write(connector+"/profiles/"+strconv.Itoa(n), "")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.operation(one, "previous.app")
			spoil(h)
			if kept := h.start(running); !said(kept, "previous.app", errConfiguration) {
				t.Error(kept)
			}
			h.wantImages(one + "/previous.app")
		})
	}
	t.Run("a connector that never wrote a profile", func(t *testing.T) {
		h := newHome(t)
		h.operation(one, "previous.app")
		h.write(connector+"/computer-authority/a", "")
		h.start(running)
		h.wantImages()
	})
}

func (h *home) link(name string) {
	h.Helper()
	at := filepath.Join(h.profile, name)
	h.check(os.MkdirAll(filepath.Dir(at), 0o700))
	h.check(os.Symlink("/nonexistent", at))
}
