package connector

import "testing"

func TestSelectAppAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "selectApp", SelectApp)
}

func TestRestartedAppAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "restartedApp", func(t *testing.T, input struct {
		Settings Settings `json:"settings"`
	}) any {
		if app := RestartedApp(input.Settings); app != nil {
			return map[string]any{"app": app}
		}
		return map[string]any{}
	})
}
