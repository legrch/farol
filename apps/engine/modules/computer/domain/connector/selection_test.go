package connector

import "testing"

func TestSelectAppAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "selectApp", func(settings Settings, input appRow) (Delta, error) {
		return SelectApp(settings, AppSelection(input))
	})
}

func TestRestartedAppAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "restartedApp", func(t *testing.T, input struct {
		Settings settingsRow `json:"settings"`
	}) any {
		if app := RestartedApp(input.Settings.value()); app != nil {
			return map[string]any{"app": appRow(*app)}
		}
		return map[string]any{}
	})
}
