//go:build darwin || linux

package preservation

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

var receiptDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
var receiptVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$`)
var receiptDecimal = regexp.MustCompile(`^(0|[1-9][0-9]{0,19})$`)

// receipt encodes the already confirmed predecessor; it grants no access to the profile.
func receipt(source release.Build, proof updater.Closure, profileDigest string) ([]byte, error) {
	start := proof.Desktop.ProcessStart
	at := proof.Receipt.StartedAt
	instant, err := time.Parse("2006-01-02T15:04:05.000Z", at)
	validStart := utf8.ValidString(start) && start != "" && len(utf16.Encode([]rune(start))) <= 256 && strings.TrimSpace(start) == start
	for _, c := range start {
		if c < 0x20 || c == 0x7f {
			validStart = false
		}
	}
	if !proof.Confirms(proof) || proof.Desktop.PID > 9007199254740991 ||
		!validStart || err != nil || instant.Format("2006-01-02T15:04:05.000Z") != at ||
		len(source.Version) > 128 || !receiptVersion.MatchString(source.Version) ||
		!receiptDigest.MatchString(source.Digest) || !receiptDigest.MatchString(source.BuildID) ||
		!receiptDigest.MatchString(profileDigest) || !receiptDigest.MatchString(proof.Receipt.LastQuitSHA256) ||
		!receiptDecimal.MatchString(proof.Receipt.StateIdentity.Device) || !receiptDecimal.MatchString(proof.Receipt.StateIdentity.Inode) ||
		proof.Receipt.StateIdentity.Inode == "0" {
		return nil, errInventory
	}
	type build struct {
		Digest  string `json:"digest"`
		Version string `json:"version"`
		BuildID string `json:"buildId"`
	}
	type identity struct {
		Device string `json:"device"`
		Inode  string `json:"inode"`
	}
	type predecessor struct {
		PID           int64    `json:"pid"`
		ProcessStart  string   `json:"processStart"`
		StartedAt     string   `json:"startedAt"`
		QuitDigest    string   `json:"quitDigest"`
		StateIdentity identity `json:"stateIdentity"`
	}
	value := struct {
		Schema        string      `json:"schema"`
		Source        build       `json:"source"`
		Predecessor   predecessor `json:"predecessor"`
		ProfileDigest string      `json:"profileDigest"`
		AppDigest     string      `json:"appDigest"`
		App           string      `json:"app"`
		Profile       string      `json:"profile"`
	}{
		Schema: "farol.closed-installed-pair-preservation/1",
		Source: build{source.Digest, source.Version, source.BuildID},
		Predecessor: predecessor{proof.Desktop.PID, start, at, proof.Receipt.LastQuitSHA256,
			identity{proof.Receipt.StateIdentity.Device, proof.Receipt.StateIdentity.Inode}},
		ProfileDigest: profileDigest, AppDigest: source.Digest, App: appName, Profile: profileName,
	}
	// Encoder's disabled HTML escaping matches JSON.stringify for arbitrary process text.
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil || out.Len() > 4096 {
		return nil, errInventory
	}
	// encoding/json escapes these two runes even with HTML escaping disabled,
	// whereas JSON.stringify emits them literally. Respect escaped backslashes.
	raw := []byte(out.String())
	var result []byte
	for i := 0; i < len(raw); {
		if raw[i] == '\\' && i+1 < len(raw) {
			if i+6 <= len(raw) && (string(raw[i:i+6]) == `\u2028` || string(raw[i:i+6]) == `\u2029`) {
				if raw[i+5] == '8' {
					result = append(result, "\u2028"...)
				} else {
					result = append(result, "\u2029"...)
				}
				i += 6
				continue
			}
			result = append(result, raw[i], raw[i+1])
			i += 2
			continue
		}
		result = append(result, raw[i])
		i++
	}
	return result, nil
}
