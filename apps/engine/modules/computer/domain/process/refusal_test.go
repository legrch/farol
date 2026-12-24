package process

import "testing"

func TestRefusalReasonsAreClosed(t *testing.T) {
	for _, reason := range []NativeRefusalReason{RefusalAdmissionPolicy, RefusalConfinementPolicy, RefusalExecutableIntegrity, RefusalWorkspaceRootIdentity,
		RefusalCwdFence, RefusalDirectoryPolicy, RefusalFilesystemPolicy, RefusalRuntimeIntegrity, RefusalHelperPreflight, RefusalUnclassified} {
		if ParseNativeRefusalReason(string(reason)) != reason {
			t.Error(reason)
		}
	}
	for _, value := range []string{"", "future_reason", "/outside/private token=fixture"} {
		if ParseNativeRefusalReason(value) != RefusalUnclassified {
			t.Error("guessed", value)
		}
	}
	if (&NativeFailure{Reason: "/outside/private"}).Error() != "PROCESS_NATIVE_UNAVAILABLE" {
		t.Error("the message carries the reason")
	}
}
