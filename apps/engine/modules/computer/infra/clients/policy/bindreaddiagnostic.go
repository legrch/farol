package policy

import clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"

func (o *Client) BindReadDiagnostic(params clientport.BindReadDiagnosticParams) (string, error) {
	request := params.Request
	value := params.Snapshot

	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return "", err
	}
	return selected.BindReadDiagnostic(clientport.BindReadDiagnosticParams{
		Request:  request,
		Snapshot: value,
	})
}
