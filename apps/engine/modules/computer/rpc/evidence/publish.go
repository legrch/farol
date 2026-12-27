package evidence

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var exporting = invocation.Call[wire.SupportExportRequest, *computerv1.SupportExported]{
	Request: "SupportExportRequest", Response: "SupportExportResponse", Ended: ended[wire.SupportExportRequest],
	Result: func(out *computerv1.SupportExported) (any, error) {
		return wire.SupportExportResponse{FileName: out.GetFileName(), Bytes: out.GetBytes(), Sha256: out.GetSha256()}, nil
	},
}

// Export writes one report into the file the owner chose.
func (s *Server) Export(ctx context.Context, in *computerv1.SupportExport) (*computerv1.SupportExported, error) {
	cmd, err := command(in)
	if err != nil {
		return nil, err
	}
	result, err := s.publisher.Publish(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return &computerv1.SupportExported{FileName: result.FileName, Bytes: result.Bytes, Sha256: result.SHA256}, nil
}
