package turn

import "testing"

func TestIdentityAndDocumentPredicates(t *testing.T) {
	other := identity("b")
	sameTurn := identity("a")
	sameTurn.TurnID = "turn-other"
	zeroGeneration := identity("a")
	zeroGeneration.Generation = 0
	spaced := identity("a")
	spaced.TaskID = "has space"
	for _, c := range []struct {
		name string
		got  bool
		want bool
	}{
		{"valid identity", identity("a").valid(), true},
		{"zero identity", Identity{}.valid(), false},
		{"zero generation", zeroGeneration.valid(), false},
		{"task id with space", spaced.valid(), false},
		{"same task, other turn", identity("a").sameTask(sameTurn), true},
		{"other task", identity("a").sameTask(other), false},
	} {
		if c.got != c.want {
			t.Fatal(c.name, c.got, c.want)
		}
	}
	home := Document{
		ProviderState:      ProviderHome,
		ViewID:             "view",
		ViewGeneration:     1,
		DocumentGeneration: 1,
	}
	bound := Document{
		ProviderState:      ProviderBound,
		ViewID:             "view",
		ViewGeneration:     1,
		DocumentGeneration: 1,
		ConversationID:     "conversation",
	}
	legacy := Document{
		ViewID:             "view",
		ViewGeneration:     1,
		DocumentGeneration: 1,
		ConversationID:     "conversation",
	}
	homeWithConversation := home
	homeWithConversation.ConversationID = "conversation"
	boundWithoutConversation := bound
	boundWithoutConversation.ConversationID = ""
	noViewGeneration := home
	noViewGeneration.ViewGeneration = 0
	for _, c := range []struct {
		name string
		got  bool
		want bool
	}{
		{"home without conversation", home.valid(), true},
		{"bound with conversation", bound.valid(), true},
		{"home with conversation", homeWithConversation.valid(), false},
		{"bound without conversation", boundWithoutConversation.valid(), false},
		{"zero view generation", noViewGeneration.valid(), false},
		{"legacy bound document", legacy.valid(), true},
		{"legacy state", legacy.EffectiveProviderState() == ProviderBound, true},
		{"explicit home is not inferred", home.EffectiveProviderState() == ProviderHome, true},
	} {
		if c.got != c.want {
			t.Fatal(c.name, c.got, c.want)
		}
	}
}
