package verdict

import "github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

// Ended is what one event says of how its operation ended. Exactly one of the
// three is there: what the sender states, what the action answered or threw, or
// that it threw before it answered at all.
func Ended(kind string, in fields.Object) (Verdict, bool, bool) {
	said := 0
	for _, key := range []string{"stated", "answered", "thrown"} {
		if _, ok := in[key]; ok {
			said++
		}
	}
	if said != 1 {
		return Verdict{}, false, false
	}
	if raw, ok := in["stated"]; ok {
		stated, valid := fields.Members(raw)
		outcome, known := fields.One(stated["outcome"], Done, Refused, Failed, Unknown, Pending)
		code, texted := fields.Text(stated["code"])
		if !valid || !known || !stated.Closed([]string{"outcome", "code"}) || (!texted && !fields.Null(stated["code"])) {
			return Verdict{}, false, false
		}
		return Verdict{outcome, code}, texted, true
	}
	var out Verdict
	if raw, ok := in["answered"]; ok {
		answer, valid := fields.Members(raw)
		rejected, flagged := false, true
		if value, there := answer["rejected"]; there {
			rejected, flagged = fields.Boolean(value)
		}
		if !valid || !flagged || !answer.Closed([]string{"value"}, "rejected") {
			return Verdict{}, false, false
		}
		out = answered(kind, answer["value"], rejected)
	} else {
		if string(in["thrown"]) != "true" {
			return Verdict{}, false, false
		}
		out = coded("OPERATION_SYNC_THROW")
	}
	return out, out.Code != "", true
}
