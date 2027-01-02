package filesystem

import clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"

// RequestSize is the encoded length of one write, edit or remove request.
func (Digester) RequestSize(input clientport.MutationDigestInput) (int, error) {
	raw, err := requestBytes(input)
	return len(raw), err
}
