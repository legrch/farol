package selection

import "testing"

func TestAssetIsFoundByItsExactName(t *testing.T) {
	release := Release{Assets: []Asset{{Name: "a"}, {Name: "b", Size: 2}}}
	if asset, ok := release.asset("b"); !ok || asset.Size != 2 {
		t.Fatalf("%+v %t", asset, ok)
	}
	if _, ok := release.asset("B"); ok {
		t.Fatal("another name found")
	}
}

func TestAssetName(t *testing.T) {
	for name, want := range map[string]bool{"farol-release.json": true, "a": true, "": false, ".a": false, "a/b": false, "a..b": false, "a b": false, "a\n": false} {
		if assetName(name) != want {
			t.Fatalf("%q", name)
		}
	}
}
