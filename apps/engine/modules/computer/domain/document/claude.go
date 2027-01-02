package document

var claudeGrant = strict(orderedFolders,
	field{"generation", positive()},
	field{"enabled", boolean()},
	field{"folders", array(64, strict(nil, field{"workspaceId", identifier}, field{"access", oneOf("read", "write")}))},
	field{"commands", oneOf("none", "workspace")},
)

func orderedFolders(value *Object) bool {
	previous := ""
	for _, member := range value.List("folders") {
		id := member.(*Object).Text("workspaceId")
		if id <= previous {
			return false
		}
		previous = id
	}
	return true
}
