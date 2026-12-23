package codex

// Inspection is what the platform says about a file's code signature. The zero
// value proves nothing.
type Inspection struct {
	// Unsupported says that this platform cannot judge a signature.
	Unsupported bool
	// Unfinished says that the platform did not answer in time.
	Unfinished bool
	// Verified says that the signature is intact, whoever made it.
	Verified bool
	// Trusted says that the platform itself matched the signer against OpenAI's
	// requirement.
	Trusted bool
	// Team is the signer's own text. It never decides trust.
	Team string
}

// Origin is who a candidate comes from, as far as it is proven.
type Origin string

const (
	SignedByOpenAI Origin = "signed-by-openai"
	OtherTeam      Origin = "signature-other-team"
	Unsigned       Origin = "unsigned"
	UnknownOrigin  Origin = "unknown"
)

// Classify names the origin. Only an intact signature that also matched the
// requirement is OpenAI's; the signer's text alone never is.
func Classify(i Inspection) Origin {
	switch {
	case i.Unsupported, i.Unfinished:
		return UnknownOrigin
	case i.Verified && i.Trusted:
		return SignedByOpenAI
	case i.Trusted:
		return UnknownOrigin
	case i.Verified && i.Team != "":
		return OtherTeam
	case !i.Verified && i.Team == "":
		return Unsigned
	}
	return UnknownOrigin
}
