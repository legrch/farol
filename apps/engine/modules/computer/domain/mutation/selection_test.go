package mutation

import "testing"

func TestASelectionNamesItsOperationInItsOwnScope(t *testing.T) {
	owner := Owner{
		OperationID: "op",
		OwnerID:     "owner",
		ProfileID:   "profile",
		ComputerID:  "computer",
	}
	settings := SettingsSelection{
		OperationID:        "op",
		OwnerID:            "owner",
		ProfileID:          "profile",
		ComputerID:         "computer",
		ComputerGeneration: MaxSafeInteger,
	}
	connector := Identity{
		Scope:       ScopeConnector,
		OperationID: "op",
		OwnerID:     "owner",
		ProfileID:   "profile",
		ComputerID:  "computer",
	}
	of := connector
	of.Scope = ScopeOwnerSettings
	if owner.Identity() != connector || (Selection{Owner: owner}).Identity() != connector || settings.Identity() != of {
		t.Fatal(owner.Identity(), settings.Identity())
	}
	if !owner.Valid() || !settings.Valid() {
		t.Fatal("a whole selection refused")
	}
	for name, change := range map[string]func(*Owner){
		"operation": func(v *Owner) { v.OperationID = "" },
		"owner":     func(v *Owner) { v.OwnerID = "" },
		"profile":   func(v *Owner) { v.ProfileID = "" },
		"computer":  func(v *Owner) { v.ComputerID = "" },
	} {
		asked := owner
		change(&asked)
		edit := SettingsSelection{
			OperationID: asked.OperationID,
			OwnerID:     asked.OwnerID,
			ProfileID:   asked.ProfileID,
			ComputerID:  asked.ComputerID,
		}
		if asked.Valid() || edit.Valid() {
			t.Error(name, "is missing and accepted")
		}
	}
	settings.ComputerGeneration++
	if settings.Valid() {
		t.Error("an unsafe generation is accepted")
	}
}
