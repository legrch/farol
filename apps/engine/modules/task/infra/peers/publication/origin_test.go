package publication

import (
	"testing"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestOriginNamesThePublicationAsItIsNow(t *testing.T) {
	source, _ := selected()
	p := New(source, admitted)
	own := codex.ProfileOrigin{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
	}
	if got := p.Origin(); got != own {
		t.Fatal("wrong origin", got)
	}
	source.identity.OwnerID, own.OwnerID = "other", "other"
	if got := p.Origin(); got != own {
		t.Fatal("the origin was kept instead of read", got)
	}
	source.absent = true
	var missing *publicationpeer.Server
	for _, absent := range []Client{p, New(missing, admitted), New(nil, admitted)} {
		if got := absent.Origin(); got != (codex.ProfileOrigin{}) {
			t.Fatal("an absent publication has an origin", got)
		}
	}
}
