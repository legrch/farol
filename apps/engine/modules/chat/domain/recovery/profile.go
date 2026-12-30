package recovery

// RecoveryProfile identifies the profile selected for terminal recording.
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
