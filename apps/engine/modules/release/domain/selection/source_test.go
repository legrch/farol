package selection

import (
	"strings"
	"testing"
)

const releasedFile = "https://github.com/" + repository + "/releases/download/v1.2.3/app.zip"

func TestSourceAdmitsOnlyTheExactAddresses(t *testing.T) {
	page := pageURL(0)
	for url, want := range map[string]Source{
		page:              SourcePage,
		page + "&page=2":  SourcePage,
		page + "&page=10": SourcePage,
		releasedFile:      SourceAsset,

		"":                   SourceNone,
		page + "&page=1":     SourceNone,
		page + "&page=11":    SourceNone,
		page + "&page=02":    SourceNone,
		page + "&page=2&x=1": SourceNone,
		"https://api.github.com/repos/" + retiredRepository + "/releases?per_page=100": SourceNone,
		"https://api.github.com/repos/" + repository + "/releases/latest":              SourceNone,
		releasedFile + "?x=1": SourceNone,
		releasedFile + " ":    SourceNone,
		releasedFile + "\n":   SourceNone,
		strings.Replace(releasedFile, "https:", "http:", 1):              SourceNone,
		strings.Replace(releasedFile, "github.com", "evil.example", 1):   SourceNone,
		strings.Replace(releasedFile, "github.com", "u@github.com", 1):   SourceNone,
		strings.Replace(releasedFile, "github.com", "github.com:443", 1): SourceNone,
		strings.Replace(releasedFile, "/v1.2.3/", "/1.2.3/", 1):          SourceNone,
		strings.Replace(releasedFile, "/v1.2.3/app.zip", "/v1/a/b", 1):   SourceNone,
		strings.Replace(releasedFile, "/app.zip", "/../app.zip", 1):      SourceNone,
		strings.Replace(releasedFile, "/app.zip", "/%61pp.zip", 1):       SourceNone,
		strings.Replace(releasedFile, repository, retiredRepository, 1):  SourceNone,
	} {
		if got := SourceOf(url); got != want {
			t.Errorf("%q = %v, want %v", url, got, want)
		}
	}
	if SourcePage.Ceiling() != maxPageBytes || SourceAsset.Ceiling() != maxManifestBytes || SourceNone.Ceiling() != 0 {
		t.Error("a source lost its ceiling")
	}
}

func TestHostedAdmitsOnlyAFileOfTheAssetHost(t *testing.T) {
	for location, want := range map[string]bool{
		assetHost + "x":                        true,
		assetHost + "opaque?signature=a%2Fb&c": true,
		assetHost:                              false,
		assetHost + "?x":                       false,
		assetHost + "x#y":                      false,
		assetHost + "x y":                      false,
		assetHost + "x\r\ny":                   false,
		assetHost + `x\y`:                      false,
		assetHost + "\u00e9":                   false,
		"":                                     false,
		"/x":                                   false,
		releasedFile:                           false,
		"https://githubusercontent.com/x":      false,
		"http://release-assets.githubusercontent.com/x":              false,
		"https://u:p@release-assets.githubusercontent.com/x":         false,
		"https://release-assets.githubusercontent.com:444/x":         false,
		"https://release-assets.githubusercontent.com.evil.example/": false,
	} {
		if got := Hosted(location); got != want {
			t.Errorf("%q = %v, want %v", location, got, want)
		}
	}
}
