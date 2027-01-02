package policy

import (
	"testing"
)

func TestNoCatalogueWithoutAService(t *testing.T) {
	var service *Service
	if _, err := service.DescribePolicy(t.Context(), DescribePolicyQuery{Harness: "codex"}); err == nil || err.Error() != CatalogueUnavailable {
		t.Fatal(err)
	}
}
