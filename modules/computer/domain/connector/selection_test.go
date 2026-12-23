package connector

import "testing"

func TestSelectAppAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "selectApp", SelectApp)
}
