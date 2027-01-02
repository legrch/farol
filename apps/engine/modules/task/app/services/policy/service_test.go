package policy

import (
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
)

func TestTheCatalogueNeedsBothPolicyAndDecoder(t *testing.T) {
	configured, decoder := catalogueFixture()
	for name, service := range map[string]*Service{
		"no service": nil,
		"no policy":  New(Deps{Catalogue: decoder}),
		"empty policy": New(Deps{
			Policy:    policycap.New(policycap.Deps{}),
			Catalogue: decoder,
		}),
		"no decoder": New(Deps{Policy: policycap.New(policycap.Deps{Decoder: cataloguePolicyStub{configured}})}),
	} {
		if _, err := service.DescribePolicy(t.Context(), DescribePolicyQuery{Harness: "codex"}); err == nil || err.Error() != CatalogueUnavailable {
			t.Errorf("%s: %v", name, err)
		}
	}
}
