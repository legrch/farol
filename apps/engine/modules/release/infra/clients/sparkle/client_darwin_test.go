//go:build darwin && cgo

package sparkle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestIncompletePackageStaysPassive(t *testing.T) {
	app := filepath.Join(t.TempDir(), "Test.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents", "Frameworks", "Sparkle.framework"), 0700); err != nil {
		t.Fatal(err)
	}
	backend := filepath.Join(app, "Contents", "Resources", "app", "farol-backend")
	c := New(backend)
	if update.Possible(c.Place()) {
		t.Fatal("missing policy permitted updates")
	}
	staged, err := c.Check(t.Context(), nil)
	if staged || err != nil || c.Install(t.Context()) != nil {
		t.Fatal("passive client staged an update")
	}
	c.Discard()
}

// This is metadata only. The empty framework never loads an updater.
func TestOuterPolicyAndInstalledRelease(t *testing.T) {
	const policy = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
 <key>CFBundleIdentifier</key><string>test.farol.fixture</string>
 <key>CFBundleVersion</key><string>78</string>
 <key>CFBundleShortVersionString</key><string>1.2.3</string>
 <key>SUFeedURL</key><string>https://example.invalid/feed.xml</string>
 <key>SUPublicEDKey</key><string>fixture</string>
 <key>SUVerifyUpdateBeforeExtraction</key><true/>
 <key>SURequireSignedFeed</key><true/>
 <key>SURequireFeedBundleIdentifier</key><true/>
 <key>SURequireInstallApproval</key><true/>
 <key>SURequireAtomicInstall</key><true/>
 <key>SUEnableAutomaticChecks</key><false/>
 <key>SUAutomaticallyUpdate</key><false/>
 <key>SUAllowsAutomaticUpdates</key><false/>
 <key>SUAllowsKeyRotationBeforeExtraction</key><false/>
 <key>SUEnableSystemProfiling</key><false/>
 <key>SUSignedFeedFailureExpirationInterval</key><integer>0</integer>
</dict></plist>`
	for name, tc := range map[string]struct {
		policy   string
		possible bool
	}{
		"complete":         {policy, true},
		"wrong type":       {strings.Replace(policy, "<true/>", "<integer>1</integer>", 1), false},
		"no approval":      {strings.Replace(policy, "SURequireInstallApproval", "MissingApproval", 1), false},
		"automatic":        {strings.Replace(policy, "<false/>", "<true/>", 1), false},
		"wrong expiration": {strings.Replace(policy, "<integer>0", "<integer>1", 1), false},
		"no key":           {strings.Replace(policy, "SUPublicEDKey", "MissingKey", 1), false},
	} {
		t.Run(name, func(t *testing.T) {
			contents := filepath.Join(t.TempDir(), "Host.app", "Contents")
			framework := filepath.Join(contents, "Frameworks", "Sparkle.framework")
			if err := os.MkdirAll(framework, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(tc.policy), 0600); err != nil {
				t.Fatal(err)
			}
			updater := New(filepath.Join(contents, "Resources", "app", "farol-backend"))
			if update.Possible(updater.Place()) != tc.possible || tc.possible && updater.Installed() != (update.Release{Version: "1.2.3", Build: "78"}) {
				t.Fatalf("place %+v, installed %+v", updater.Place(), updater.Installed())
			}
		})
	}
}
