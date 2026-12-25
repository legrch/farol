package desktop

import (
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"strings"
	"testing"
)

func binding() client.DesktopLifetimeBinding {
	return client.DesktopLifetimeBinding{Schema: "farol.desktop-helper-lifetime/1", OperationID: strings.Repeat("a", 32), Action: "apply", Location: "shared",
		Source:      client.DesktopLifetimeBuild{BuildID: strings.Repeat("b", 64), Digest: strings.Repeat("c", 64), Version: "0.5.2"},
		Target:      client.DesktopLifetimeBuild{BuildID: strings.Repeat("d", 64), Digest: strings.Repeat("e", 64), Version: "0.5.3"},
		Predecessor: client.DesktopLifetimeProcess{PID: 10, Start: "Sat Oct 31 23:31:30 2026"}, Helper: client.DesktopLifetimeProcess{PID: 11, Start: "Sat Oct 31 23:31:35 2026"}, Deadline: 1001}
}

func TestBindingRefusesWrongCustodyAndRenewedDeadline(t *testing.T) {
	if !Valid(binding(), 10, 1000) {
		t.Fatal("valid binding refused")
	}
	for name, change := range map[string]func(*client.DesktopLifetimeBinding){
		"schema":                  func(b *client.DesktopLifetimeBinding) { b.Schema = "other" },
		"operation":               func(b *client.DesktopLifetimeBinding) { b.OperationID = "x" },
		"action":                  func(b *client.DesktopLifetimeBinding) { b.Action = "retry" },
		"location":                func(b *client.DesktopLifetimeBinding) { b.Location = "other" },
		"source":                  func(b *client.DesktopLifetimeBinding) { b.Source.BuildID = "x" },
		"same-content":            func(b *client.DesktopLifetimeBinding) { b.Target.Digest = b.Source.Digest },
		"guardian-as-predecessor": func(b *client.DesktopLifetimeBinding) { b.Predecessor.PID = 12 },
		"helper-is-desktop":       func(b *client.DesktopLifetimeBinding) { b.Helper.PID = 10 },
		"missing-birth":           func(b *client.DesktopLifetimeBinding) { b.Helper.Start = "" },
		"expired":                 func(b *client.DesktopLifetimeBinding) { b.Deadline = 1000 },
		"renewed":                 func(b *client.DesktopLifetimeBinding) { b.Deadline = 301001 },
	} {
		t.Run(name, func(t *testing.T) {
			b := binding()
			change(&b)
			if Valid(b, 10, 1000) {
				t.Fatal("invalid binding accepted")
			}
		})
	}
}
