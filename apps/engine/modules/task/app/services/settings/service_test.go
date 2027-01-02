package settings_test

import (
	"strings"
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	settingssvc "github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
)

func TestComparisonIsUnavailableWithoutItsDependencies(t *testing.T) {
	resolver := policycap.New(policycap.Deps{
		Decoder:   policyclient.JSONDecoder{},
		Digester:  policyclient.SHA256Digester{},
		Supported: []string{"codex"},
	})
	broken := policycap.New(policycap.Deps{
		Decoder:  policyclient.JSONDecoder{},
		Digester: badDigest{},
	})
	decoder := settingsclient.JSONDecoder{}
	comparator := settingsclient.JSONComparator{}
	for name, svc := range map[string]*settingssvc.Service{
		"no service":     nil,
		"no decoder":     settingssvc.New(nil, resolver, comparator),
		"no policy":      settingssvc.New(decoder, nil, comparator),
		"no comparator":  settingssvc.New(decoder, resolver, nil),
		"digest failure": settingssvc.New(decoder, broken, comparator),
		"empty policy":   settingssvc.New(decoder, policycap.New(policycap.Deps{}), comparator),
	} {
		changed, err := compared(svc, t.Context(), []byte(fixtureJSON), []byte(fixtureJSON))
		failure, ok := err.(*settingssvc.Failure)
		if changed || !ok || failure.Code != settingssvc.Unavailable || strings.Contains(err.Error(), "private") {
			t.Errorf("%s: %v %v", name, changed, err)
		}
	}
}
