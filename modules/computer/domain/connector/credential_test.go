package connector

import "testing"

func TestRecordCredentialAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "recordCredential", func(settings Settings, input struct {
		Credential Credential `json:"credential"`
	}) (Delta, error) {
		return RecordCredential(settings, input.Credential)
	})
}

func TestCredentialFenceAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "beginCredential", func(settings Settings, _ none) (Delta, error) {
		return BeginCredential(settings)
	})
	replay(t, "completeCredential", func(settings Settings, input struct {
		TunnelID   string  `json:"tunnelId"`
		Generation uint64  `json:"generation"`
		Revision   *uint64 `json:"revision"`
	}) (Delta, error) {
		return CompleteCredential(settings, input.TunnelID, input.Generation, input.Revision)
	})
	replay(t, "releaseCredential", func(settings Settings, input struct {
		Generation uint64 `json:"generation"`
		Revision   uint64 `json:"revision"`
	}) (Delta, error) {
		return ReleaseCredential(settings, input.Generation, input.Revision)
	})
}
