package protocol_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	nativeinput "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	nativeprotocol "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestRelaunchComposesActualInputPolicyAndCodecAgainstOriginalPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/relaunch-golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Source string `json:"source"`
		SHA256 string `json:"sha256"`
		Cases  []struct {
			Name       string          `json:"name"`
			Request    json.RawMessage `json:"request"`
			Completion string          `json:"completion"`
			Helper     struct {
				PID          int64  `json:"pid"`
				ProcessStart string `json:"processStart"`
			} `json:"helper"`
			PrivateLaunch *string  `json:"privateLaunch"`
			Arguments     []string `json:"arguments"`
			Error         string   `json:"error"`
		} `json:"cases"`
	}
	if json.Unmarshal(raw, &fixture) != nil || fixture.Source != "resources/native/update_helper.py" || len(fixture.Cases) != 11 {
		t.Fatal("invalid original oracle fixture")
	}
	original, err := os.ReadFile("../../../../../../../resources/native/update_helper.py")
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(normalizeOriginalHelper(t, original))
	if hex.EncodeToString(digest[:]) != fixture.SHA256 {
		t.Fatal("original helper source identity changed")
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			api, err := protocolapp.Binder{Parser: inputapp.NewRequests(nativeinput.JSONDecoder{}), Codec: nativeprotocol.JSONCodec{}}.Bind(context.Background(), c.Request)
			if err != nil {
				t.Fatalf("real input parser refused oracle request: %v", err)
			}
			arguments, err := api.BuildRelaunchArguments(context.Background(), c.Completion, release.HelperSelfIdentity{PID: c.Helper.PID, ProcessStart: c.Helper.ProcessStart})
			// Historical oracle refusals depended only on a removed private-path
			// parameter. The same requests now select the admitted canonical slot.
			if c.Error == "launch_image_unconfirmed" || c.Error == "launch_image_unexpected" {
				var request struct{ Home, InstallLocation string }
				if json.Unmarshal(c.Request, &request) != nil {
					t.Fatal("invalid request")
				}
				want := request.Home + "/Applications/Farol.app"
				if request.InstallLocation == "shared" {
					want = "/Applications/Farol.app"
				}
				if err != nil || len(arguments) != 5 || arguments[2] != want || strings.Contains(arguments[2], "launch-Farol.app") {
					t.Fatalf("canonical launch arguments=%q err=%v", arguments, err)
				}
				return
			}
			if c.Error != "" {
				var failure *protocolapp.Failure
				if !errors.As(err, &failure) || failure.Code != c.Error || failure.Internal || arguments != nil {
					t.Fatalf("refusal=%v arguments=%v, want %s", err, arguments, c.Error)
				}
				return
			}
			want := append([]string(nil), c.Arguments...)
			if c.PrivateLaunch != nil && len(want) >= 3 {
				// The original helper opened its private capture. The product now
				// now opens the permanent Applications slot without a private GUI.
				want[2] = "/Applications/Farol.app"
			}
			if err != nil || !reflect.DeepEqual(arguments, want) {
				t.Fatalf("arguments=%q err=%v, want %q", arguments, err, want)
			}
		})
	}
}

func TestRelaunchCodecBoundsEscapedBytesAndKeepsHintShape(t *testing.T) {
	codec := nativeprotocol.JSONCodec{}
	hint := client.HelperRelaunchHint{OperationID: strings.Repeat("a", 32), Action: "apply", Phase: "completed", BuildID: strings.Repeat("b", 64), Helper: release.HelperSelfIdentity{PID: 5678}}
	base, err := codec.Relaunch(hint)
	if err != nil || strings.HasSuffix(string(base), "\n") {
		t.Fatalf("hint encoding: %q %v", base, err)
	}
	hint.Helper.ProcessStart = strings.Repeat("x", 2048-len(base))
	exact, err := codec.Relaunch(hint)
	if err != nil || len(exact) != 2048 {
		t.Fatalf("exact byte boundary: %d %v", len(exact), err)
	}
	hint.Helper.ProcessStart += "x"
	if _, err := codec.Relaunch(hint); err != client.ErrHelperSize {
		t.Fatal("oversize hint accepted", err)
	}
	hint.Helper.ProcessStart = strings.Repeat("\x7f", 400)
	if _, err := codec.Relaunch(hint); err != client.ErrHelperSize {
		t.Fatal("escaped oversize hint accepted", err)
	}
	hint.Helper.ProcessStart = strings.Repeat("x", 2049)
	if _, err := codec.Relaunch(hint); err != client.ErrHelperSize {
		t.Fatal("unbounded field accepted", err)
	}
	hint.Helper.ProcessStart = string([]byte{0xff})
	if _, err := codec.Relaunch(hint); err != client.ErrHelperEncoding {
		t.Fatal("malformed Unicode accepted", err)
	}
	hint.Helper.ProcessStart = "<>&é😀\x7f\n"
	encoded, err := codec.Relaunch(hint)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range encoded {
		if b >= 0x7f || b == '\n' {
			t.Fatalf("hint not ASCII single line: %q", encoded)
		}
	}
	if !strings.Contains(string(encoded), "<>&\\u00e9\\ud83d\\ude00\\u007f\\n") {
		t.Fatalf("original escaping changed: %s", encoded)
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(encoded, &object) != nil || len(object) != 5 {
		t.Fatalf("wrong closed hint shape: %s", encoded)
	}
}

// Restore the exact original bytes used by the historical Python oracles.
// The sole accepted delta is the separately tested predecessor boundary.
func normalizeOriginalHelper(t *testing.T, source []byte) []byte {
	t.Helper()
	text := string(source)
	for _, line := range []string{
		"    # 0.5.7 cannot read 0.5.8 send-requested or extended history records.\n",
		"            or (source == \"0.5.7\" and target == \"0.5.8\")\n",
	} {
		if strings.Count(text, line) != 1 {
			t.Fatal("expected reviewed predecessor boundary missing or duplicated")
		}
		text = strings.Replace(text, line, "", 1)
	}
	return []byte(text)
}
