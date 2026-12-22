package appidentity

import (
	"context"
	"testing"
)

func TestStrictJSON(t *testing.T) {
	bad := []string{
		`,"version":"1.2.3-preview.4"`, `,"\u0076ersion":"1.2.3-preview.4"`, `,"unknown":{"x":1,"\u0078":2}`,
		`,"unknown":"\ud800"`, `,"unknown":"\udc00"`, `,"unknown":"\ud800\u0041"`, `,"unknown":"\uQQQQ"`, `,"unknown":NaN`, `,"unknown":01`, `,"unknown":"\q"`, `,"unknown":"` + string([]byte{255}) + `"`,
	}
	for _, s := range bad {
		wantCode(t, Verify(context.Background(), xmlDoc(""), jsonDoc(s), testVersion, testID), InvalidJSON)
	}
	for _, suffix := range []string{"{}", "null", " garbage"} {
		wantCode(t, Verify(context.Background(), xmlDoc(""), append(jsonDoc(""), suffix...), testVersion, testID), InvalidJSON)
	}
	for _, s := range []string{`,"unknown":"\ud83d\ude00"`, `,"unknown":{"x":1e999,"a":[null,false,true]}`, `,"unknown":"\\ud800"`} {
		if e := Verify(context.Background(), xmlDoc(""), jsonDoc(s), testVersion, testID); e != nil {
			t.Fatal(e)
		}
	}
}
