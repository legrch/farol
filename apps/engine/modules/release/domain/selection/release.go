package selection

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
)

const (
	manifestName     = "farol-release.json"
	maxReleaseAssets = 32
	maxNoteUnits     = 4096
)

// Asset is one uploaded file of a release, at its only possible address.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Size int64  `json:"size"`
}

// Release is one published entry of the release list. Notes are untrusted
// presentation text, never HTML and no authority to install.
type Release struct {
	Tag, Version, Notes string
	Assets              []Asset
}

var (
	tagForm   = regexp.MustCompile(`^v[0-9][0-9A-Za-z.-]{0,128}$`)
	assetForm = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

func assetName(name string) bool {
	return assetForm.MatchString(name) && !strings.Contains(name, "..")
}

func assetURL(tag, name string) string {
	return "https://github.com/" + repository + "/releases/download/" + tag + "/" + name
}

// asset is the release's file of that name.
func (r Release) asset(name string) (Asset, bool) {
	index := slices.IndexFunc(r.Assets, func(asset Asset) bool { return asset.Name == name })
	if index < 0 {
		return Asset{}, false
	}
	return r.Assets[index], true
}

// readRelease reads one entry. A draft is no release: found is false.
func readRelease(value any) (release Release, found bool, refusal Refusal) {
	object, _ := value.(map[string]any)
	tag, _ := object["tag_name"].(string)
	page, _ := object["html_url"].(string)
	draft, drafted := object["draft"].(bool)
	prerelease, marked := object["prerelease"].(bool)
	assets, listed := object["assets"].([]any)
	if !tagForm.MatchString(tag) || !drafted || !marked || !listed || len(assets) > maxReleaseAssets ||
		page != "https://github.com/"+repository+"/releases/tag/"+tag {
		return Release{}, false, ReleaseInvalid
	}
	version, ok := ParseVersion(tag[1:])
	if !ok {
		return Release{}, false, ReleaseInvalid
	}
	if draft {
		return Release{}, false, ""
	}
	// A stable release must not advertise a prerelease version or vice versa.
	if prerelease != (len(version.Prerelease) > 0) {
		return Release{}, false, ReleaseInvalid
	}
	release = Release{Tag: tag, Version: tag[1:]}
	for _, value := range assets {
		asset, ok := readAsset(value, tag)
		if _, taken := release.asset(asset.Name); !ok || taken {
			return Release{}, false, WrongProvenance
		}
		release.Assets = append(release.Assets, asset)
	}
	// Oversized notes are ignored instead of cut.
	if body, _ := object["body"].(string); document.Units(body) <= maxNoteUnits {
		release.Notes = strings.TrimFunc(body, blank)
	}
	return release, true, ""
}

func readAsset(value any, tag string) (Asset, bool) {
	object, _ := value.(map[string]any)
	name, _ := object["name"].(string)
	url, _ := object["browser_download_url"].(string)
	size, sized := document.Whole(object["size"])
	if !assetName(name) || url != assetURL(tag, name) || !sized || size < 1 || size > maxArchiveBytes ||
		object["state"] != "uploaded" {
		return Asset{}, false
	}
	return Asset{Name: name, URL: url, Size: size}, true
}

// blank is what the desktop trims, which is not quite Go's white space.
func blank(char rune) bool {
	return strings.ContainsRune("\t\n\v\f\r\u2028\u2029\ufeff", char) || unicode.Is(unicode.Zs, char)
}
