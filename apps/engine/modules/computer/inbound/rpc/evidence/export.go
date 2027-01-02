package evidence

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var exporting = invocation.Call[wire.SupportExportRequest, *computerv1.SupportExported]{
	Request:  "SupportExportRequest",
	Response: "SupportExportResponse",
}

// Export writes one report for a launch without a pipe: body is the request of the
// desktop's own command, decoded as that pipe decodes it. It reports false, and
// publisher is not asked, for a body that is no request. A refusal of publisher
// stays the error it is.
func Export(publisher Publisher) func(context.Context, []byte) (wire.SupportExportResponse, bool, error) {
	return func(ctx context.Context, body []byte) (wire.SupportExportResponse, bool, error) {
		cmd, ok := read(body)
		if !ok {
			return wire.SupportExportResponse{}, false, nil
		}
		result, err := publisher.PublishReport(ctx, cmd)
		if err != nil {
			return wire.SupportExportResponse{}, true, err
		}
		return wire.SupportExportResponse{
			FileName: result.FileName,
			Bytes:    result.Bytes,
			Sha256:   result.SHA256,
		}, true, nil
	}
}

// Export writes one report into the file the owner chose.
func (s *Server) Export(ctx context.Context, in *computerv1.SupportExport) (*computerv1.SupportExported, error) {
	cmd, err := command(in)
	if err != nil {
		return nil, err
	}
	result, err := s.publisher.PublishReport(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return &computerv1.SupportExported{
		FileName: result.FileName,
		Bytes:    result.Bytes,
		Sha256:   result.SHA256,
	}, nil
}
