package custody

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
)

var (
	errClaimRoot      = errors.New("CONNECTOR_APP_VERIFICATION_ROOT_INVALID")
	errClaimUnsafe    = errors.New("CONNECTOR_APP_VERIFICATION_ROOT_UNSAFE")
	errClaimChallenge = errors.New("CONNECTOR_APP_VERIFICATION_CHALLENGE_INVALID")
)

// Claims are the claims of one private folder, which the launch of the
// connector made. It is never created or repaired here.
type Claims struct {
	root   string
	synced func(string) error
}

var _ repo.VerificationClaims = (*Claims)(nil)

// OpenClaims names the folder of the claims.
func OpenClaims(root string) (*Claims, error) {
	if !filepath.IsAbs(root) {
		return nil, errClaimRoot
	}
	return &Claims{root: filepath.Clean(root), synced: syncDirectory}, nil
}

func (c *Claims) target(challengeSHA256 string) (string, error) {
	if !connector.ValidDigest(challengeSHA256) {
		return "", errClaimChallenge
	}
	info, err := os.Lstat(c.root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || !owned(info) || info.Mode().Perm()&0o077 != 0 {
		return "", errClaimUnsafe
	}
	return filepath.Join(c.root, connector.ClaimName(challengeSHA256)), nil
}

// Claimed reports whether the challenge is consumed.
func (c *Claims) Claimed(challengeSHA256 string) (bool, error) {
	target, err := c.target(challengeSHA256)
	if err != nil {
		return false, err
	}
	switch _, err = os.Lstat(target); {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, nil
}

// Claim creates the claim exclusively and syncs it and its folder. A claim that
// fails once the file was created stays: it consumes the challenge and grants
// nothing.
func (c *Claims) Claim(challengeSHA256 string, record []byte) error {
	target, err := c.target(challengeSHA256)
	if err != nil {
		return fmt.Errorf("%w: %w", repo.ClaimAbsent, err)
	}
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	switch {
	case errors.Is(err, fs.ErrExist):
		return repo.ClaimConsumed
	case err != nil:
		return fmt.Errorf("%w: %w", repo.ClaimAbsent, err)
	}
	_, err = file.Write(record)
	if err == nil {
		err = file.Sync()
	}
	if closed := file.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	return c.synced(c.root)
}
