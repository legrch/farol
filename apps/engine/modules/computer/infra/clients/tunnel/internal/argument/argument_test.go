//go:build unix

package argument

import (
	"slices"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/tests/support/tunnelfixture"
)

func TestConfigureAndDoctorCommands(t *testing.T) {
	type mcp struct {
		ProgramPath        string
		Command            string
		LaunchContractPath string
	}
	selected := func(m mcp) clientport.TunnelMCP {
		return clientport.TunnelMCP{
			Program:        m.ProgramPath,
			Command:        m.Command,
			LaunchContract: m.LaunchContractPath,
		}
	}
	var rows struct {
		Configure []struct {
			ProfileRoot         string
			TunnelID            string
			CredentialReference string
			Mcp                 mcp
			Arguments           []string
			Doctor              []string
		}
		RefusedCommand []struct {
			Mcp  mcp
			Code string
		}
		TunnelID []struct {
			Value string
			Code  string
		}
		CredentialReference []struct {
			Value string
			Code  string
		}
	}
	tunnelfixture.Golden(t, "tunnel-command.json", &rows)
	if len(rows.Configure) == 0 || len(rows.RefusedCommand) == 0 || len(rows.TunnelID) == 0 || len(rows.CredentialReference) == 0 {
		t.Fatal("no rows")
	}
	code := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	for _, row := range rows.Configure {
		arguments, err := ConfigureArguments(row.ProfileRoot, row.TunnelID, row.CredentialReference, selected(row.Mcp))
		tunnelfixture.Must(t, err)
		if !slices.Equal(arguments, row.Arguments) {
			t.Errorf("configure %q", arguments)
		}
		if !slices.Equal(DoctorArguments(row.ProfileRoot), row.Doctor) {
			t.Errorf("doctor %q", DoctorArguments(row.ProfileRoot))
		}
	}
	for _, row := range rows.RefusedCommand {
		if _, err := ConfigureArguments("/p", "t", "file:/k", selected(row.Mcp)); row.Code == "" || code(err) != row.Code {
			t.Errorf("%+v: %v", row.Mcp, err)
		}
	}
	for _, row := range rows.TunnelID {
		if got := code(ValidateProfile(row.Value, "file:/k")); got != row.Code {
			t.Errorf("tunnel id %q: %q", row.Value, got)
		}
	}
	for _, row := range rows.CredentialReference {
		if got := code(ValidateProfile("t", row.Value)); got != row.Code {
			t.Errorf("reference %q: %q", row.Value, got)
		}
	}
}
