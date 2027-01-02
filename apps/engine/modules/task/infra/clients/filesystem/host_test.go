//go:build unix

package filesystem

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

const bundled = "/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"

func TestTheBundledCodexOfChatGPTIsOneOfItsPlaces(t *testing.T) {
	places := placesOf("/home/owner", "arm64").Fixed
	if places[1] != (codex.Place{
		Path:   bundled,
		Source: codex.SourceChatGPTApp,
	}) || places[0].Source != places[1].Source {
		t.Fatal(places)
	}
}

// The places are exactly those the desktop's discovery recorded as searched.
func TestPlacesAreTheDesktopsPlaces(t *testing.T) {
	raw, err := os.ReadFile("../../../app/capabilities/discover/testdata/decisions.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Home      string `json:"home"`
		Scenarios []struct {
			Name     string              `json:"name"`
			Listings map[string][]string `json:"listings"`
			Expect   struct {
				Searched []string `json:"searched"`
			} `json:"expect"`
		} `json:"scenarios"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	architectures := map[string]string{
		"nothing arm64":      "arm64",
		"nothing x64":        "amd64",
		"nothing other arch": "riscv64",
		"npm versions arm64": "arm64",
		"npm versions x64":   "amd64",
	}
	compared := 0
	for _, scenario := range fixture.Scenarios {
		architecture, ok := architectures[scenario.Name]
		if !ok {
			continue
		}
		compared++
		places := placesOf(fixture.Home, architecture)
		var searched []string
		listed := places.Fixed
		for _, listing := range places.Listings {
			searched = append(searched, listing.Directory)
			listed = append(listed, listing.Expand(scenario.Listings[listing.Directory])...)
		}
		for _, place := range listed {
			searched = append(searched, place.Path)
		}
		// The desktop knew no CodexCLI.app: it is the one place that is added.
		recorded := len(searched)
		searched = slices.DeleteFunc(searched, func(path string) bool { return path == bundled })
		if len(searched) != recorded-1 {
			t.Error(scenario.Name, "does not search the bundled Codex once")
		}
		if !slices.Equal(searched, scenario.Expect.Searched) {
			t.Error(scenario.Name, searched, scenario.Expect.Searched)
		}
	}
	if compared != len(architectures) {
		t.Fatal(compared)
	}
}

func TestPlacesNeedAnAbsoluteHome(t *testing.T) {
	for _, home := range []string{"", "relative/home"} {
		if places := placesOf(home, "arm64"); len(places.Listings) != 0 || len(places.Fixed) != 5 {
			t.Fatal(home, places)
		}
	}
	t.Setenv("HOME", "/home/owner")
	if places := Places("arm64"); len(places.Listings) != 1 || places.Listings[0].Directory != "/home/owner/.nvm/versions/node" {
		t.Fatal(places)
	}
}
