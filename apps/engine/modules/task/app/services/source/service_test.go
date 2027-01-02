package source_test

import (
	"testing"

	sourcesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
)

func TestSourceIsUnavailableWithoutItsDecoderOrResolver(t *testing.T) {
	input := []byte(fixtureJSON)
	for _, s := range []*sourcesvc.Service{
		nil,
		sourcesvc.New(nil, modelResolver()),
		sourcesvc.New(settingsclient.JSONDecoder{}, nil),
	} {
		o, e := s.ResolveSource(t.Context(), sourcesvc.ResolveSourceQuery{
			Settings:  input,
			NowMillis: now,
		})
		errorCode(t, o, e, sourcesvc.Unavailable)
	}
}
