package settings

import (
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// TaskFacts is what a saved document says to the Task module: the model
// policy, the native hosts and the folders, with nothing decided. Task selects
// and compares them; an absent member is null.
func TaskFacts(d *document.Object) *document.Object {
	decimal := func(path string) string { return strconv.FormatUint(d.Count(path), 10) }
	folders := []any{}
	for _, member := range d.List("computer.workspaces") {
		folder, _ := member.(*document.Object)
		var pairs []document.Pair
		for _, key := range []string{"workspaceId", "root", "access", "rootIdentity", "gitMetadata", "excludedPaths", "gitHistoryApproved"} {
			pairs = append(pairs, document.Pair{
				Key:   key,
				Value: folder.Get(key),
			})
		}
		folders = append(folders, document.New(pairs...))
	}
	return document.New(
		document.Pair{
			Key:   "status",
			Value: "parsed",
		},
		document.Pair{
			Key:   "tasks",
			Value: d.Get("tasks"),
		},
		document.Pair{
			Key: "nativeHosts",
			Value: document.New(
				document.Pair{
					Key:   "generation",
					Value: decimal("nativeHosts.generation"),
				},
				document.Pair{
					Key:   "route",
					Value: d.Get("nativeHosts.taskRoute"),
				},
				document.Pair{
					Key:   "host",
					Value: d.Get("nativeHosts.codex"),
				},
			),
		},
		document.Pair{
			Key: "computer",
			Value: document.New(
				document.Pair{
					Key:   "computerId",
					Value: d.Text("computer.computerId"),
				},
				document.Pair{
					Key:   "generation",
					Value: decimal("computer.generation"),
				},
				document.Pair{
					Key:   "workspaces",
					Value: folders,
				},
			),
		},
		document.Pair{
			Key: "setup",
			Value: document.New(
				document.Pair{
					Key:   "verified",
					Value: d.Get("setup.computer.verified"),
				},
				document.Pair{
					Key:   "reachable",
					Value: d.Get("setup.computer.reachable"),
				},
				document.Pair{
					Key:   "outcomeUnknown",
					Value: d.Get("setup.computer.outcomeUnknown"),
				},
			),
		},
	)
}
