package policy

import clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"

func (o *Client) BindReadDiagnostic(request clientport.ReadRequest, value clientport.ReadDiagnosticSnapshot) (string, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return "", err
	}
	return selected.BindReadDiagnostic(request, value)
}
