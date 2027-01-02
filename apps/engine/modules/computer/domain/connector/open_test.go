package connector

import (
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	desktop "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// limits are values at and beside every limit of the wire.
var limits = []string{"", "a", "0", "01", "7", "-1", "9007199254740991", "9007199254740992", "9007199254740993", "18446744073709551615",
	"18446744073709551616", "99999999999999999999", strings.Repeat("a", 63), strings.Repeat("a", 64), strings.Repeat("A", 64), strings.Repeat("a", 65),
	strings.Repeat("a", 128), strings.Repeat("a", 129), strings.Repeat("b", 256), strings.Repeat("b", 257), "-a", "a b", "a/b:c.d_e-f", "a\n", "a\x00", "\xff", "ж"}

// A command is refused before the session exactly where the desktop's wire
// refuses it.
func TestACommandHasTheShapeOfItsWire(t *testing.T) {
	root, parent := "/profile/launch", "parent"
	from := identity.Binding{
		BuildID:             "build",
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "before",
		ConnectorGeneration: "7",
	}
	open := OpenCommand{
		Publication: identity.Publication{
			Fence:              "9",
			StoreRevision:      "4",
			SettingsRevision:   "8",
			Generation:         "3",
			ApprovalDigest:     strings.Repeat("a", 64),
			PublishOperationID: "publication",
		},
		RuntimeID:           "runtime",
		ConnectorGeneration: "7",
		LaunchDigest:        strings.Repeat("b", 64),
	}
	bindingOf := func(b identity.Binding) desktop.ComputerConnectorBinding {
		return desktop.ComputerConnectorBinding{
			BuildId:             b.BuildID,
			ProfileId:           b.ProfileID,
			BackendGeneration:   b.BackendGeneration,
			RuntimeId:           b.RuntimeID,
			ConnectorGeneration: b.ConnectorGeneration,
		}
	}
	accepted := 0
	compare := func(name string) {
		t.Helper()
		p := open.Publication
		request := desktop.ComputerConnectorOpen{
			Publication: desktop.ComputerAuthorityPublication{
				Fence:              p.Fence,
				StoreRevision:      p.StoreRevision,
				SettingsRevision:   p.SettingsRevision,
				Generation:         p.Generation,
				ApprovalDigest:     p.ApprovalDigest,
				PublishOperationId: p.PublishOperationID,
			},
			RuntimeId:           open.RuntimeID,
			ConnectorGeneration: open.ConnectorGeneration,
			LaunchDigest:        open.LaunchDigest,
			LifecycleRoot:       open.LifecycleRoot,
		}
		if open.RecoveryFrom != nil {
			binding := bindingOf(*open.RecoveryFrom)
			request.RecoveryFrom = &binding
		}
		want := envelope.ValidateValue("ComputerConnectorOpen", request) == nil
		if got := open.Shaped(); got != want {
			t.Errorf("open, %s: %v, the wire says %v", name, got, want)
		}
		closing, reply := CloseCommand{
			Binding:            from,
			OriginalStopParent: parent,
		}, desktop.ComputerConnectorClose{Binding: bindingOf(from)}
		if parent != "" {
			reply.OriginalStopParent = &parent
		}
		if got, closes := closing.Shaped(), envelope.ValidateValue("ComputerConnectorClose", reply) == nil; got != closes {
			t.Errorf("close, %s: %v, the wire says %v", name, got, closes)
		}
		if want {
			accepted++
		}
	}
	// Absent members first, then each of them present, then every member at every
	// limit. An empty root passes the shape.
	compare("nothing optional")
	open.LifecycleRoot = &root
	compare("a root")
	open.RecoveryFrom = &from
	compare("everything")
	if accepted != 3 {
		t.Fatal("the fixture has no shape", accepted)
	}
	for i, member := range []*string{&open.Publication.Fence, &open.Publication.StoreRevision, &open.Publication.SettingsRevision,
		&open.Publication.Generation, &open.Publication.ApprovalDigest, &open.Publication.PublishOperationID, &open.RuntimeID,
		&open.ConnectorGeneration, &open.LaunchDigest, &root, &from.BuildID, &from.ProfileID, &from.BackendGeneration,
		&from.RuntimeID, &from.ConnectorGeneration, &parent} {
		good := *member
		for _, value := range limits {
			*member = value
			compare(strconv.Itoa(i) + " " + strconv.Quote(value))
		}
		*member = good
	}
}
