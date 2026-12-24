//go:build darwin || linux

package engine

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	recoverydomain "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	recoverynative "github.com/legrch/farol/apps/engine/modules/chat/infra/native/recovery"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/pkg/profile"
)

// recovery is what the closed profile's recovery reader says of the Computer
// root as it stands, beside a Chat and a Task root of the shape it expects.
func (fx *fixture) recovery(t *testing.T) error {
	t.Helper()
	base := filepath.Join(fx.root, "recovery")
	must(t, os.RemoveAll(base))
	chat, task := filepath.Join(base, "chat"), filepath.Join(base, "task")
	for _, directory := range []string{base, chat, filepath.Join(chat, "chat-results"), task} {
		must(t, os.Mkdir(directory, 0o700))
	}
	for _, name := range []string{"chat-lifecycle.claim", "chat-lifecycle.json", "chat-handoff.claim", "chat-handoff-0001.attempt", "chat-handoff-0001.commit"} {
		must(t, os.WriteFile(filepath.Join(chat, name), nil, 0o600))
	}
	root := func(path string) profile.Root {
		device, inode := identity(t, path)
		return profile.Root{Path: path, ProfileID: profileID, Device: device, Inode: inode, OwnerUID: uint32(os.Geteuid()), Mode: 0o700}
	}
	return recoverynative.Namespaces(context.Background(), root(filepath.Join(fx.profile, "computer")), root(chat), root(task), 1)
}

// A profile in which the owner stopped and checked the connector is still one the
// closed profile's recovery reads. Any other file in the Computer root refuses
// it.
func TestTheRecoveryReadsAComputerRootItsWritersUsed(t *testing.T) {
	t.Parallel()
	fx, e, _ := serving(t)
	// A second folder stops the connector first, under a Stop the ledger records.
	e.authority("add-another", fx.another(t))
	e.end(t)
	computer := filepath.Join(fx.profile, "computer")
	store, err := accessrepo.Open(computer, accessrepo.Binding{ProfileID: profileID, OwnerID: ownerID, ComputerID: computerID}, accessrepo.Clock{})
	must(t, err)
	_, first, err := store.ClaimConnectionCheck(context.Background(), check.Request{OperationID: "00000000-0000-4000-8000-000000000001",
		Fingerprint: digest("check"), ProfileID: profileID, OwnerID: ownerID, ComputerID: computerID})
	must(t, err)
	must(t, store.Close())
	if !first {
		t.Fatal("no connection check was claimed")
	}
	for _, name := range []string{"computer-stop-prerequisite.json", "computer-connection-check-history.json"} {
		if _, err := os.Lstat(filepath.Join(computer, name)); err != nil {
			t.Fatal("the writers made no", name, err)
		}
	}
	if err := fx.recovery(t); err != nil {
		t.Fatal("a used profile is refused:", err)
	}
	for _, name := range []string{"computer-unknown.json", ".computer-access-0.tmp", "computer-access.json.bak", ".DS_Store"} {
		path := filepath.Join(computer, name)
		must(t, os.WriteFile(path, nil, 0o600))
		if err := fx.recovery(t); err == nil {
			t.Fatal("admitted", name)
		}
		must(t, os.Remove(path))
	}
}

// rootName is how Computer's stores spell a name of their own in their root, or
// the beginning of a private one.
var rootName = regexp.MustCompile(`^(?:\.(?:computer|mutation)-.*|computer-[a-z-]+(\..*)?|mutations.*)$`)

// Every name Computer's stores spell for their root is one the recovery
// inventory knows. A new file of theirs fails here until the inventory says what
// recovery makes of it.
func TestTheRecoveryInventoryKnowsEveryNameOfComputerStores(t *testing.T) {
	t.Parallel()
	// Spelled like a name of the root and not admitted to it, with the reason.
	refused := map[string]string{
		"computer-transition.json": "no product caller writes it, and the mark it puts in the lock already refuses the root",
		"mutations-leftovers":      "only builds no release carried made it, and a fresh start empties and removes it",
		"computer-leftovers":       "a directory of the desktop's state directory, outside the profile",
		"computer-authority":       "a directory of the connector's state, outside the profile, and the source of a refusal",
		"computer-approval":        "the source of a refusal, no file",
		"computer-policy":          "the source of a refusal, no file",
	}
	admitted := func(name string) bool {
		_, required := recoverydomain.ComputerNames()[name]
		return required || recoverydomain.ComputerExtra(name)
	}
	found := map[string]bool{}
	for _, directory := range []string{"access", "mutation"} {
		sources, err := filepath.Glob(filepath.Join("..", "..", "apps", "engine", "modules", "computer", "infra", "repos", directory, "*.go"))
		must(t, err)
		if len(sources) == 0 {
			t.Fatal("no sources of", directory)
		}
		for _, source := range sources {
			if strings.HasSuffix(source, "_test.go") {
				continue
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), source, nil, 0)
			must(t, err)
			ast.Inspect(parsed, func(node ast.Node) bool {
				if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING {
					if name, err := strconv.Unquote(literal.Value); err == nil && rootName.MatchString(name) {
						found[name] = true
					}
				}
				return true
			})
		}
	}
	// The scan sees the names it is there to see.
	for _, name := range []string{"computer-access.json", "computer-stop-prerequisite.present", ".computer-transition-", ".mutation-writer.lock", "mutations"} {
		if !found[name] {
			t.Fatal("the scan no longer finds", name)
		}
	}
	for name := range found {
		switch {
		case strings.HasSuffix(name, "-"):
			// The beginning of a private name: both of its endings are admitted.
			for _, end := range []string{"first.tmp", strings.Repeat("0", 32) + ".tmp"} {
				if !admitted(name + end) {
					t.Error("recovery does not know the private file", name+end)
				}
			}
		case refused[name] != "":
			if admitted(name) {
				t.Error("admitted and listed as refused:", name)
			}
		case !admitted(name):
			t.Error("recovery does not know", name)
		}
	}
}
