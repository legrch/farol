package publication

import "testing"

func TestTheUnknownOutcomeIsOneValue(t *testing.T) {
	if Unknown() != Unknown() || Unknown().Error() != "COMPUTER_PUBLICATION_UNKNOWN" {
		t.Fatal(Unknown())
	}
}
