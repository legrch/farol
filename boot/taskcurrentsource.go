package boot

import (
	sourceapp "github.com/legrch/farol/modules/task/app/services/currentsource"
	modelapp "github.com/legrch/farol/modules/task/app/services/modelpolicy"
	sourcect "github.com/legrch/farol/modules/task/contracts/currentsource"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	settingsnative "github.com/legrch/farol/modules/task/infra/currentsettings"
	modelnative "github.com/legrch/farol/modules/task/infra/modelpolicy"
)

func newTaskCurrentSource() *sourcect.Contract {
	policy := modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
	return sourcect.New(sourceapp.New(settingsnative.JSONDecoder{}, taskpublication.Models(policy)))
}
