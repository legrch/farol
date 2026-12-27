package desktop

import "os"

// Inherited is the channel over the two descriptors that the desktop passed on, the
// one to write first. Without them there is none.
func Inherited(descriptors [2]int) *Channel {
	if descriptors == [2]int{} {
		return nil
	}
	return NewChannel(os.NewFile(uintptr(descriptors[0]), "desktop-lifetime-send"), os.NewFile(uintptr(descriptors[1]), "desktop-lifetime-receive"))
}
