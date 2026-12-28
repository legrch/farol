package client

// UpdaterCodec is the native protocol codec set.
type UpdaterCodec interface {
	HelperProtocolCodec
	HelperSlotBindingCodec
	HelperRelaunchCodec
	HelperSenderCodec
}
