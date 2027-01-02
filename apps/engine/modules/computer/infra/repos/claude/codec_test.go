package claude

import (
	"strings"
	"testing"
)

func TestPointerBytes(t *testing.T) {
	value := launch()
	raw, err := encode(value)
	must(t, err)
	want := `{"schema":1,"launchFile":"/run/computer-go-launch.json","launchSha256":"` + value.SHA256 + `","runtimeId":"runtime-1","connectorGeneration":"7"}`
	if string(raw) != want {
		t.Fatal(string(raw))
	}
	for _, invalid := range []string{
		strings.Replace(want, `"schema":1`, `"schema":"1"`, 1),
		strings.Replace(want, `"schema":1`, `"schema":2`, 1),
		strings.Replace(want, `"schema":1`, `"schema":1,"token":"extra"`, 1),
		strings.Replace(want, `"runtimeId":"runtime-1",`, "", 1),
		strings.Replace(want, "runtimeId", "RuntimeId", 1),
		strings.Replace(want, `"7"`, "7", 1),
		strings.Replace(want, `"7"`, `"07"`, 1),
		strings.Replace(want, `"7"`, `"0"`, 1),
		strings.Replace(want, `"7"`, `"9007199254740992"`, 1),
		strings.Replace(want, "/run/", "../", 1),
		want + "{}",
	} {
		_, err := decode([]byte(invalid))
		refused(t, err)
	}
	value.File = "/" + strings.Repeat("x", 4000) + value.File
	if !value.Valid() {
		t.Fatal("the path alone fits")
	}
	_, err = encode(value)
	refused(t, err)
}
