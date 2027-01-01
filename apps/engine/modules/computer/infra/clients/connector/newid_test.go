package connector

import (
	"regexp"
	"testing"
)

func TestNewIDReturnsDistinctRandomUUIDs(t *testing.T) {
	shape := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	first, err := IDs{}.NewID()
	if err != nil || !shape.MatchString(first) {
		t.Fatal(first, err)
	}
	second, err := IDs{}.NewID()
	if err != nil || !shape.MatchString(second) || first == second {
		t.Fatal(first, second, err)
	}
}
