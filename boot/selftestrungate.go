package boot

import selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"

// selfTestRunLease is the self-test service's whole-run fence: an internal
// exclusion token, not authority to touch a workspace. The selected
// operations still acquire their ordinary authority.
type selfTestRunLease = selftestsvc.Run
