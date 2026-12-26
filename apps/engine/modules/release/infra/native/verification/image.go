//go:build unix

package verification

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
)

// Image is the source of the tools: the image that the desktop captured of the
// running application, or the tools of an installation that has none. The desktop
// says which one it is; that it still is what was captured is measured here.
type Image struct {
	trees client.TreeMeasure
	pin   signature.Pin
	mu    sync.Mutex
	image delivery.Image
}

var _ client.DeliveryImage = (*Image)(nil)

// NewImage measures with trees. Until Select it has no tools. pin is the publisher
// of this build.
func NewImage(trees client.TreeMeasure, pin signature.Pin) *Image {
	return &Image{trees: trees, pin: pin}
}

// Select names the image of the next package.
func (i *Image) Select(image delivery.Image) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.image = image
}

// Tools admits the tools for one package.
func (i *Image) Tools(context.Context) (Tools, error) {
	i.mu.Lock()
	image := i.image
	i.mu.Unlock()
	for _, path := range []string{image.Extractor, image.Verifier, image.Node} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || image.App != "" && !strings.HasPrefix(path, image.App+"/") {
			return Tools{}, errFile
		}
	}
	tools := Tools{Extractor: image.Extractor, Verifier: image.Verifier, Node: image.Node}
	if image.App == "" {
		if i.pin.Set() {
			// Nothing says what the extractor of this installation has to be.
			return Tools{}, errFile
		}
		return tools, nil
	}
	if i.pin.Set() {
		tools.Pin = func() (string, error) { return extractorOf(image) }
	}
	tools.Recheck = func(ctx context.Context) error {
		// Nobody else can reach the image, and it is still the measured one.
		above, err := stage.Private(filepath.Dir(image.App))
		if err != nil {
			return err
		}
		if err := above.Close(); err != nil {
			return err
		}
		return i.trees.Measure(ctx, image.App, image.Digest)
	}
	return tools, nil
}

// extractorOf is what the build manifest of the captured application says of its
// extractor. The whole image is measured before it is asked, and the package that
// is judged has no part in it.
func extractorOf(image delivery.Image) (digest string, err error) {
	inside := strings.TrimPrefix(verification.Manifest, verification.App+"/")
	if filepath.Dir(image.Extractor) != filepath.Join(image.App, filepath.Dir(inside)) {
		return "", errFile
	}
	root, err := os.OpenRoot(image.App)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	data, err := document(root, inside, verification.MaxDocumentBytes)
	if err != nil {
		return "", err
	}
	digest, ok := verification.ExtractorDigest(data)
	if !ok {
		return "", errFile
	}
	return digest, nil
}
