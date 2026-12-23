package session

import (
	"regexp"
	"testing"
)

func TestCheckpointNames(t *testing.T) {
	shape := regexp.MustCompile(`^checkpoint-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	first, err := IDs{}.Checkpoint()
	second, _ := IDs{}.Checkpoint()
	if err != nil || !shape.MatchString(first) || first == second {
		t.Fatal(first, second, err)
	}
}
