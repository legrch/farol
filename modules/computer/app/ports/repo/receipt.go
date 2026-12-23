package repo

import "github.com/legrch/farol/modules/computer/domain/receipt"

// ReceiptRoot is a launch root held open while a cleanup is proven.
type ReceiptRoot interface {
	// Identity is the device and inode of the held directory.
	Identity() (device, inode string)
	// Same reports whether the root's name still leads to the held, private
	// directory.
	Same() bool
	// Read and Clear are Receipt's, made in the held directory whatever its
	// name leads to by now.
	Read() (*receipt.Receipt, error)
	Clear() error
	Sync() error
	Release() error
}

// Receipt is the connector verification receipt of one launch root.
type Receipt interface {
	// Read answers nil when there is no receipt. It creates and repairs
	// nothing, and an unreadable or foreign file is an error.
	Read() (*receipt.Receipt, error)
	// Clear removes a private receipt file, whatever it holds.
	Clear() error
	// Hold makes the root private and opens it.
	Hold() (ReceiptRoot, error)
	// Seal fills in the digests of a cleanup proof from the receipt that was
	// there before it, if any.
	Seal(proof receipt.Proof, prior *receipt.Receipt) (receipt.Proof, error)
}
