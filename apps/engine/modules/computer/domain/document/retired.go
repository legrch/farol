package document

// What an older build saved for the check by a one-time challenge. A file that
// holds it is still read; none of it is written again.

// The instructions only that check gave.
var challengeSteps = map[string]bool{
	legacyPendingApp: true,
	"Attach this connector in ChatGPT, run the one-time challenge, then check its receipt.": true,
	"Verify the ChatGPT attachment with a one-time challenge.":                              true,
	"The app check stopped before sending. Reconnect to prepare a new challenge.":           true,
}

// The only text that tells a still older build's pending external Send apart
// from a credential or runtime effect.
const legacyPendingApp = "Check the pending ChatGPT connection result before sending another check."

// retired is the document without it. A proof of the present tunnel and
// connector generation becomes the confirmation. A pending app check is dropped,
// and with it the unknown outcome that only it stood for.
func retired(d *Object) *Object {
	c := d.At("connectors.secureMcp")
	pending := c.Flag("appVerificationPending") || unmarkedPending(d)
	for _, name := range []string{"attachment", "lastVerifiedAttachment"} {
		proof := c.At(name)
		if c.At("confirmed") == nil && proof != nil && proof.Text("tunnelId") == c.Text("tunnelId") &&
			proof.Count("connectorGeneration") == c.Count("generation") {
			c = c.With("confirmed", New(
				Pair{"tunnelId", proof.Get("tunnelId")},
				Pair{"connectorGeneration", proof.Get("connectorGeneration")},
				Pair{"confirmedAt", proof.Get("verifiedAt")},
			))
		}
	}
	for _, name := range []string{"appVerificationPending", "challenge", "attachment", "lastVerifiedAttachment"} {
		c = c.Without(name)
	}
	next := d.With("connectors.secureMcp", c).Without("setup.connect.verified")
	// An unknown runtime is a cause of its own.
	if pending && c.Text("runtime.state") != "outcome_unknown" {
		next = next.With("setup.connect.outcomeUnknown", false)
	}
	if challengeSteps[next.Text("setup.connect.needsAction")] {
		var action any
		if c.At("confirmed") == nil {
			action = "Test the app in ChatGPT."
		}
		next = next.With("setup.connect.needsAction", action)
	}
	return next
}

// unmarkedPending reports the one outcome-unknown flag a still older build set
// for an external Send and nothing else, without a mark beside it.
func unmarkedPending(d *Object) bool {
	runtime := d.At("connectors.secureMcp.runtime")
	challenge := d.At("connectors.secureMcp.challenge")
	return d.Flag("setup.connect.outcomeUnknown") &&
		d.Text("setup.connect.needsAction") == legacyPendingApp &&
		runtime != nil && runtime.Text("state") == "ready" && challenge != nil &&
		runtime.Count("connectorGeneration") == d.Count("connectors.secureMcp.generation") &&
		runtime.Count("computerGeneration") == d.Count("computer.generation") &&
		challenge.Text("runtimeGeneration") == runtime.Text("runtimeGeneration") &&
		challenge.Text("buildId") == runtime.Text("buildId") &&
		challenge.Count("computerGeneration") == runtime.Count("computerGeneration")
}
