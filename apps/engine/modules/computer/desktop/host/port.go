package host

import (
	"context"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Desktop is the facts' owner as the authority, the start and the resume ask
// it. A question the owner does not answer is taken as the careful one.
type Desktop struct {
	Owner *app.Service
	// Notify says that what the window shows about a file mark moved; nil
	// tells nobody.
	Notify func()
}

var (
	_ capability.Admissions    = Desktop{}
	_ capability.StartDesktop  = Desktop{}
	_ capability.ResumeDesktop = Desktop{}
)

func (d Desktop) facts() app.FactsResult {
	held, err := d.Owner.Facts(context.Background(), app.FactsQuery{})
	if err != nil {
		return app.FactsResult{Closed: true, Quit: true, Agent: true, Configuring: true, Editing: true, Task: true}
	}
	return *held
}

// Closed reports a Quit or an installed update.
func (d Desktop) Closed() bool { return d.facts().Closed }

// Quitting reports a Quit.
func (d Desktop) Quitting() bool { return d.facts().Quit }

// AgentActive reports a native Agent.
func (d Desktop) AgentActive() bool { return d.facts().Agent }

// SetAgentActive records whether an Agent runs as its admission ends.
func (d Desktop) SetAgentActive(running bool) {
	// The owner holds it in memory and refuses nothing.
	_, _ = d.Owner.Agent(context.Background(), app.AgentCommand{Running: running})
}

// Configuring reports a configuration request being served.
func (d Desktop) Configuring() bool { return d.facts().Configuring }

// Fresh reports a session that never owned a tunnel an earlier run left.
func (d Desktop) Fresh() bool { return d.facts().Fresh }

// Fence is what the launch recovery of the execution fence left.
func (d Desktop) Fence() *connector.FenceRecovery { return d.facts().Fence }

// entry is the file of the app's directory that the tunnel client runs.
const entry = "computer-mcp.cjs"

// Resources rechecks and names what the tunnel client runs.
func (d Desktop) Resources(ctx context.Context) (client.TunnelMCP, error) {
	held, err := d.Owner.Resources(ctx, app.ResourcesQuery{})
	if err != nil {
		return client.TunnelMCP{}, err
	}
	return client.TunnelMCP{Electron: held.Executable, Entry: filepath.Join(held.Directory, entry)}, nil
}

// Shipped is the tunnel client the app carries, nil where the desktop named none.
func (d Desktop) Shipped() *client.TunnelExecutable {
	if told := d.facts().Told; told != nil {
		return told.Client
	}
	return nil
}

// Runtime is the runtime a folder check records, empty for an offline one.
func (d Desktop) Runtime() string {
	if told := d.facts().Told; told != nil {
		return told.Runtime
	}
	return ""
}

// Directories are what the tunnel client is given as HOME and TMPDIR; false
// until the desktop named both.
func (d Desktop) Directories() (home, temp string, ok bool) {
	told := d.facts().Told
	if told == nil || told.Home == "" || told.Temp == "" {
		return "", "", false
	}
	return told.Home, told.Temp, true
}

// Facts is the desktop's admissions at one moment.
func (d Desktop) Facts() capability.ResumeFacts {
	held := d.facts()
	return capability.ResumeFacts{Closed: held.Closed, Agent: held.Agent, Editing: held.Editing, Task: held.Task}
}

// Quiet holds tasks and edits off until release; false where something is under
// way or nothing is admitted.
func (d Desktop) Quiet() (func(), bool) { return d.quiet(app.QuietCommand{}) }

// QuietForUpdate is Quiet as an installed update asks for it: also over a closed
// desktop, and without asking about an Agent. It holds Work off too.
func (d Desktop) QuietForUpdate() (func(), bool) { return d.quiet(app.QuietCommand{Update: true}) }

func (d Desktop) quiet(command app.QuietCommand) (func(), bool) {
	held, err := d.Owner.Quiet(context.Background(), command)
	if err != nil || held.Release == nil {
		return nil, false
	}
	return held.Release, true
}

// Work begins work that only an update waits for; false while one holds the
// desktop, and then nothing was begun.
func (d Desktop) Work() (leave func(), begun bool) {
	result, err := d.Owner.Work(context.Background(), app.WorkCommand{})
	if err != nil || result.Leave == nil {
		return nil, false
	}
	return result.Leave, true
}

// Changed tells the listener, where there is one.
func (d Desktop) Changed() {
	if d.Notify != nil {
		d.Notify()
	}
}

// EnterEdit enters one edit under its operation, which the desktop may have
// entered too: one operation is one entry. False where nothing is admitted or a
// drain holds edits off; then nothing was entered.
func (d Desktop) EnterEdit(operation string) (leave func(), entered bool) {
	result, err := d.Owner.Enter(context.Background(), app.EnterCommand{Operation: operation, Kind: app.Edit})
	if err != nil || result.Admission != app.Entered {
		return nil, false
	}
	return func() { _, _ = d.Owner.Leave(context.Background(), app.LeaveCommand{Operation: operation}) }, true
}
