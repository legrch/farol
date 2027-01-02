package intent

import (
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

func selection(s intent.Selection) conversationpeer.Selection {
	return conversationpeer.Selection{
		Provider:         s.Provider,
		Alias:            s.Alias,
		AccountID:        s.AccountID,
		ModelID:          s.ModelID,
		Effort:           s.Effort,
		Mode:             s.Mode,
		ToolsEnabled:     s.ToolsEnabled,
		ConnectorID:      s.ConnectorID,
		ConnectorGrantID: s.ConnectorGrantID,
	}
}

func resolution(r intent.Resolution) conversationpeer.ModelResolution {
	return conversationpeer.ModelResolution{
		RequestedAlias:    r.RequestedAlias,
		RequestedExecutor: r.RequestedExecutor,
		RequestedEffort:   r.RequestedEffort,
		RequestedMode:     r.RequestedMode,
		Resolved:          selection(r.Resolved),
		ConfigSHA256:      r.ConfigSHA256,
		TranslationID:     r.TranslationID,
	}
}
