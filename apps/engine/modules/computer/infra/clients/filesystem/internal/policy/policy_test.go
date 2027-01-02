package policy

import (
	"strings"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/tests/support/rootfixture"
)

// Policy-only synthetic paths: these tests never open agent stores. Physical
// identity, no-follow, authority and mutation checks retain their own suites.
func TestAgentStoresFollowDescriptorPolicy(t *testing.T) {
	const home = "/Users/example"
	for _, store := range []string{".codex", ".claude", ".Codex", ".CLAUDE"} {
		t.Run(store, func(t *testing.T) {
			for _, root := range []string{home, "/Users", home + "/" + store, home + "/" + store + "/worktrees/task/repo"} {
				p, err := Parse(home, "", clientport.Descriptor{Root: root})
				if err != nil {
					t.Fatalf("approved root %s refused: %v", root, err)
				}
				relative := "config.toml"
				if root == home {
					relative = store + "/config.toml"
				}
				if root == "/Users" {
					relative = "example/" + store + "/config.toml"
				}
				if p.Denies(strings.Split(relative, "/")) || !p.PermitsFile(relative) {
					t.Fatalf("agent store unexpectedly denied at %s", root)
				}
			}
		})
	}
}

func TestAgentStoreExplicitExclusionsAndExactFileScopesRemain(t *testing.T) {
	const home = "/Users/example"
	for _, store := range []string{".codex", ".claude"} {
		t.Run(store, func(t *testing.T) {
			d := clientport.Descriptor{
				Root:        home,
				DeniedPaths: []string{store},
			}
			p, err := Parse(home, "", d)
			if err != nil {
				t.Fatal(err)
			}
			if !p.Denies([]string{strings.ToUpper(store), "session.jsonl"}) {
				t.Fatal("explicit normalized exclusion lost")
			}
			d = clientport.Descriptor{
				Root:           home + "/" + store,
				DeniedPaths:    []string{"private"},
				ExactFilePaths: []string{"selected.txt"},
			}
			p, err = Parse(home, "", d)
			if err != nil {
				t.Fatal(err)
			}
			if !p.Denies([]string{"private", "value"}) || !p.PermitsFile("selected.txt") || p.PermitsFile("other.txt") {
				t.Fatal("descriptor scope widened")
			}
			d.ExactFilePaths = []string{}
			p, err = Parse(home, "", d)
			if err != nil || p.PermitsFile("selected.txt") {
				t.Fatal("empty exact-file grant widened", err)
			}
		})
	}
}

func TestAgentStoreChangePreservesOtherMandatoryStores(t *testing.T) {
	const home = "/Users/example"
	p, err := Parse(home, "", clientport.Descriptor{Root: home})
	if err != nil {
		t.Fatal(err)
	}
	for _, store := range []string{".ssh", ".AWS", ".gnupg", "Library/Keychains"} {
		if !p.Denies(strings.Split(store+"/value", "/")) {
			t.Fatal("mandatory denial lost", store)
		}
		_, err := Parse(home, "", clientport.Descriptor{Root: home + "/" + store + "/.codex"})
		rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	}
}

// Pure synthetic path policy only. Native filesystem cases have separate names.
func TestRepositoryConfigPureOrdinaryRoots(t *testing.T) {
	const home = "/Users/example"
	for _, root := range []string{"/repo", home + "/code/repo", home + "/code/repo/.NPMRC", home + "/code/repo/.npmrc/child", home + "grown"} {
		p, err := Parse(home, "", clientport.Descriptor{Root: root})
		if err != nil {
			t.Fatal(root, err)
		}
		var denied []string
		for _, parts := range p.denied {
			denied = append(denied, strings.Join(parts, "/"))
		}
		want := ".env,.ssh,.aws,.gnupg,.git,.git-credentials,.netrc,.pypirc,.docker/config.json,.kube/config,Library/Keychains"
		if strings.Join(denied, ",") != want {
			t.Fatal("root mandatory list changed beyond .npmrc", denied)
		}
		for _, relative := range []string{".npmrc", ".NPMRC", "nested/.npmrc"} {
			if p.Denies(strings.Split(relative, "/")) || !p.PermitsFile(relative) {
				t.Fatal("ordinary repository config denied", root, relative)
			}
		}
	}
}

func TestRepositoryConfigPureHomeAndExclusions(t *testing.T) {
	const home = "/Users/example"
	for _, root := range []string{home, "/Users", "/USERS/EXAMPLE"} {
		p, err := Parse(home, "", clientport.Descriptor{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		prefix := ""
		if root == "/Users" {
			prefix = "EXAMPLE/"
		}
		if !p.Denies(strings.Split(prefix+".NPMRC", "/")) || p.Denies(strings.Split(prefix+"code/repo/.npmrc", "/")) {
			t.Fatal("HOME-only denial misplaced", root)
		}
	}
	for _, root := range []string{home + "/.npmrc", "/USERS/EXAMPLE/.NPMRC", home + "/.NPMRC/child/repo"} {
		_, err := Parse(home, "", clientport.Descriptor{Root: root})
		rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	}
	for _, exclusion := range []string{".npmrc", "nested/.NPMRC", "nested"} {
		p, err := Parse(home, "", clientport.Descriptor{
			Root:           "/repo",
			DeniedPaths:    []string{exclusion},
			ExactFilePaths: []string{exclusion},
		})
		if err != nil || !p.Denies(strings.Split(strings.ToUpper(exclusion), "/")) {
			t.Fatal("exact-file scope bypassed exclusion", exclusion, err)
		}
	}
}

// Pure parsing coverage is deliberately separate from the TestRootFilePolicy*
// tests that open real descriptors. These do not claim native file access.
func TestRootFilePolicyParsesNamesWithoutImplicitExclusions(t *testing.T) {
	for _, root := range []string{"/owner/home", "/owner/home/.ssh", "/repo"} {
		p, err := Parse("/owner/home", authority.RootScopedFiles, clientport.Descriptor{
			FilePolicy: authority.RootScopedFiles,
			Root:       root,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{".env", ".env.production", ".npmrc", ".ssh/key", ".git/config", ".codex/config.toml", ".claude/settings.json"} {
			if p.Denies(strings.Split(name, "/")) || !p.PermitsFile(name) {
				t.Fatalf("%s/%s silently excluded", root, name)
			}
		}
	}
}

func TestRootFilePolicyParsesOnlyExplicitRestrictions(t *testing.T) {
	p, err := Parse("/owner/home", authority.RootScopedFiles, clientport.Descriptor{
		FilePolicy:     authority.RootScopedFiles,
		Root:           "/repo",
		DeniedPaths:    []string{".env", "private", "private"},
		ExactFilePaths: []string{".npmrc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.denied) != 2 || !p.Denies([]string{".ENV"}) || !p.Denies([]string{"private", "data"}) || p.Denies([]string{".npmrc"}) || !p.PermitsFile(".npmrc") || p.PermitsFile("ordinary") {
		t.Fatal("explicit denial/exact scope was weakened or duplicated")
	}
	for _, bad := range []string{"../other", "/other", "./other"} {
		if _, err := Parse("/owner/home", authority.RootScopedFiles, clientport.Descriptor{
			FilePolicy:  authority.RootScopedFiles,
			Root:        "/repo",
			DeniedPaths: []string{bad},
		}); err == nil {
			t.Fatal("bad policy path accepted")
		}
	}
}
