package id

import (
	"regexp"
	"testing"
)

func TestEveryIdentityIsANewRandomUUID(t *testing.T) {
	shape := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	seen := map[string]bool{}
	for range 100 {
		made, err := Random{}.New()
		if err != nil || !shape.MatchString(made) || seen[made] {
			t.Fatalf("%q %v", made, err)
		}
		seen[made] = true
	}
}
