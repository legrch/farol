package policy

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"

func (o *Client) BindReadDiagnostic(request client.ReadRequest, value client.ReadDiagnosticSnapshot) (string, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return "", err
	}
	return selected.BindReadDiagnostic(request, value)
}
