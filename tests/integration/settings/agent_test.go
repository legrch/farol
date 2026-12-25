package settings_test

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/desktop/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The recording also holds the two changes an earlier version made of its check
// of a native Agent. Nothing makes them any more, so the product has no such
// kinds; what they wrote is still read. They are made here as they were, for the
// rows between and after them.
var retired = map[string]func(*document.Object, string) service.ChangeCommand{
	"codexAgent": func(check *document.Object, now string) service.ChangeCommand {
		return service.ChangeCommand{
			Edit:    func(held *document.Object) (*document.Object, error) { return agentChecked(held, check, now), nil },
			Require: func(held *document.Object) bool { return agentAgrees(held, check) },
		}
	},
	"codexAgentFailure": func(input *document.Object, _ string) service.ChangeCommand {
		return service.ChangeCommand{
			Edit: func(held *document.Object) (*document.Object, error) {
				return agentFailed(held, input.Text("failure")), nil
			},
			Require: func(held *document.Object) bool { return held.At("nativeHosts.codex") != nil },
		}
	},
}

// retiredRun makes a retired change, or answers that the kind is not one.
func (d *desktop) retiredRun(kind string, input []byte, now string) (policy.Run, bool) {
	change := retired[kind]
	if change == nil {
		return nil, false
	}
	value, err := document.Decode(input)
	read, _ := value.(*document.Object)
	if err != nil || read == nil {
		d.t.Fatalf("%s: %v", kind, err)
	}
	return func(ctx context.Context, owner policy.Writes) (service.Outcome, error) {
		result, err := owner.Change(ctx, change(read, now))
		if err != nil {
			return service.Outcome{}, err
		}
		return result.Outcome, nil
	}, true
}

// agentAgrees reports a check that agrees with the selected host, its live
// check, the verified Computer folder and a settled Computer step.
func agentAgrees(held, check *document.Object) bool {
	host := held.At("nativeHosts.codex")
	live, verified := host.At("liveVerification"), held.At("setup.computer.verified")
	if host == nil || live == nil || verified == nil {
		return false
	}
	for _, key := range []string{"executableSha256", "schemaSha256"} {
		if host.Text(key) != check.Text(key) || live.Text(key) != check.Text(key) {
			return false
		}
	}
	folder := false
	for _, member := range held.List("computer.workspaces") {
		workspace, _ := member.(*document.Object)
		folder = folder || workspace.Text("workspaceId") == check.Text("workspaceId")
	}
	generation := check.Count("computerGeneration")
	return folder && live.Text("buildId") == check.Text("buildId") &&
		generation == held.Count("computer.generation") && generation == verified.Count("configRevision") &&
		verified.Text("workspaceId") == check.Text("workspaceId") && verified.Text("buildId") == check.Text("buildId") &&
		held.Text("setup.computer.reachable") == "reachable" && !held.Flag("setup.computer.outcomeUnknown")
}

// verifyStep writes the last step of setup after a check of the Agent.
func verifyStep(held *document.Object, members ...document.Pair) *document.Object {
	for _, member := range members {
		held = held.With("setup.verify."+member.Key, member.Value)
	}
	return held
}

func agentChecked(held, check *document.Object, now string) *document.Object {
	if held.At("nativeHosts.codex") == nil {
		return held
	}
	revision := held.Count("revision") + 1
	next := held.With("revision", revision).
		With("nativeHosts.codex.agentVerification", check.With("verifiedAt", now)).
		With("setup.verify", held.At("setup.verify").Without("recovery"))
	return verifyStep(next, document.Pair{Key: "visited", Value: true}, document.Pair{Key: "skipped", Value: false},
		document.Pair{Key: "configured", Value: true}, document.Pair{Key: "reachable", Value: "reachable"},
		document.Pair{Key: "verified", Value: document.New(
			document.Pair{Key: "profile", Value: "codex.native-agent.lineage/1"},
			document.Pair{Key: "configRevision", Value: float64(revision)},
			document.Pair{Key: "workspaceId", Value: check.Get("workspaceId")},
			document.Pair{Key: "runtimeGeneration", Value: check.Text("executableSha256")},
			document.Pair{Key: "buildId", Value: check.Text("buildId")},
			document.Pair{Key: "protocol", Value: check.Text("transport")},
			document.Pair{Key: "verifiedAt", Value: now})},
		document.Pair{Key: "needsAction", Value: nil}, document.Pair{Key: "unavailable", Value: nil},
		document.Pair{Key: "outcomeUnknown", Value: false})
}

func agentFailed(held *document.Object, failure string) *document.Object {
	host := held.At("nativeHosts.codex")
	if host == nil {
		return held
	}
	reachable, needs, rejoin := "unreachable", "Recheck the native Agent contract before running it again.", false
	switch failure {
	case "workspace_not_verified":
		reachable, needs = "unknown", "Verify read access to one workspace first."
	case "running":
		reachable, needs, rejoin = "unknown", "Rejoin the same native Agent assignment to collect its result.", true
	case "outcome_unknown":
		reachable, needs, rejoin = "unknown", "Inspect and explicitly rejoin the same native Agent assignment before another launch.", true
	}
	next := held.With("revision", held.Count("revision")+1).With("nativeHosts.codex.agentVerification", nil).
		With("setup.verify", held.At("setup.verify").Without("recovery"))
	if rejoin {
		next = next.With("setup.verify.recovery", "rejoin_agent")
	}
	return verifyStep(next, document.Pair{Key: "visited", Value: true}, document.Pair{Key: "skipped", Value: false},
		document.Pair{Key: "configured", Value: host.At("liveVerification") != nil}, document.Pair{Key: "reachable", Value: reachable},
		document.Pair{Key: "verified", Value: nil}, document.Pair{Key: "needsAction", Value: needs},
		document.Pair{Key: "unavailable", Value: nil}, document.Pair{Key: "outcomeUnknown", Value: failure == "outcome_unknown"})
}
