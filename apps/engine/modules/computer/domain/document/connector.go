package document

var tunnelID = matching(`^[0-9A-Za-z._:-]{1,160}$`)

// attachment, challenge and appVerificationPending are read from older files
// only; see retired.
var attachment = nullable(strict(nil,
	field{"tunnelId", sized(1, 160)},
	field{"workspaceId", nullable(identifier)},
	field{"connectorGeneration", positive()},
	field{"runtimeGeneration", sha},
	field{"computerGeneration", positive()},
	field{"buildId", sha},
	field{"challengeSha256", sha},
	field{"receiptSha256", sha},
	field{"verifiedAt", timestamp},
))

var connector = strict(nil,
	field{"generation", positive()},
	field{"profile", exactly("farol")},
	field{"tunnelId", nullable(tunnelID)},
	field{"tunnelClient", nullable(strict(nil,
		field{"executablePath", absolute}, field{"executableSha256", sha}, field{"version", version},
		field{"protocol", exactly("openai-tunnel-client/v1")}, field{"verifiedAt", timestamp}))},
	field{"credential", oneOf("missing", "stored")},
	field{"chatgptApp", optional(nullable(strict(nil,
		field{"name", matching(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$`)},
		field{"tunnelId", tunnelID}, field{"connectorGeneration", positive()})))},
	field{"runtime", nullable(strict(nil,
		field{"state", oneOf("ready", "unreachable", "outcome_unknown")}, field{"connectorGeneration", positive()},
		field{"runtimeGeneration", sha}, field{"computerGeneration", positive()},
		field{"buildId", sha}, field{"observedAt", timestamp}))},
	field{"confirmed", otherwise(null, nullable(strict(nil,
		field{"tunnelId", tunnelID}, field{"connectorGeneration", positive()}, field{"confirmedAt", timestamp})))},
	field{"appVerificationPending", optional(boolean())},
	field{"challenge", optional(nullable(strict(nil,
		field{"value", identifier}, field{"challengeSha256", sha}, field{"runtimeGeneration", sha},
		field{"computerGeneration", positive()}, field{"buildId", sha}, field{"preparedAt", timestamp})))},
	field{"attachment", optional(attachment)},
	field{"lastVerifiedAttachment", optional(attachment)},
)
