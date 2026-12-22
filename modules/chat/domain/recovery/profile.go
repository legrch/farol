package recovery

// RecoveryProfile is the selected native profile of a closed-profile recovery
// command. Its fields and their JSON spellings are those of the profile
// binding the command parses, so a selection and its pending intent keep their
// exact bytes.
type RecoveryProfile struct {
	ProfileID string
	Root      string
	Device    uint64
	Inode     uint64
}

// RecoveryRoot is one qualified native root of the selected profile.
type RecoveryRoot struct {
	Path      string
	ProfileID string
	Device    uint64
	Inode     uint64
	OwnerUID  uint32
	Mode      uint32
}
