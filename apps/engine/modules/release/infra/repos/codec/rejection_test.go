package codec

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestRejectedTargetEncoderPreservesExistingSchema(t *testing.T) {
	for _, identity := range [][2]string{{"0", "1"}, {"18446744073709551615", "18446744073709551615"}, {"0001", "123456789012345678901234567890"}} {
		value := RejectedTarget{Operation: acceptedOperation(), Device: identity[0], Inode: identity[1]}
		value.Operation.Source.Version = "alpha-😀"
		data, err := EncodeRejectedTarget(value)
		if err != nil || len(data) > MaxHelperRecordBytes || !bytes.HasSuffix(data, []byte("\n")) {
			t.Fatalf("encoding: %v", err)
		}
		decoded, err := DecodeRejectedTarget(data, value.Operation)
		if err != nil || !reflect.DeepEqual(decoded, &value) {
			t.Fatalf("existing decoder compatibility: %v", err)
		}
		other := value.Operation
		other.Target.Version += "changed"
		if _, err := DecodeRejectedTarget(data, other); !errors.Is(err, BindingMismatch) {
			t.Fatal("full operation not bound")
		}
	}
}
func TestRejectedTargetEncoderRefusesInvalidClosedValues(t *testing.T) {
	for _, kind := range []string{"id", "source", "target", "device", "inode", "wide", "unicode", "version"} {
		t.Run(kind, func(t *testing.T) {
			value := RejectedTarget{Operation: acceptedOperation(), Device: "1", Inode: "2"}
			switch kind {
			case "id":
				value.Operation.ID = "invalid"
			case "source":
				value.Operation.Source.BuildID = strings.Repeat("F", 64)
			case "target":
				value.Operation.Target.Digest = ""
			case "device":
				value.Device = "+1"
			case "inode":
				value.Inode = "١"
			case "wide":
				value.Inode = strings.Repeat("1", 31)
			case "unicode":
				value.Operation.Target.Version = string([]byte{0xff})
			case "version":
				value.Operation.Source.Version = strings.Repeat("😀", 129)
			}
			if data, err := EncodeRejectedTarget(value); data != nil || err == nil {
				t.Fatal("invalid encoding admitted")
			}
		})
	}
}
func TestRejectedTargetEncoderCannotIntroduceUnknownOrDuplicateFields(t *testing.T) {
	value := RejectedTarget{Operation: acceptedOperation(), Device: "1", Inode: "2"}
	data, err := EncodeRejectedTarget(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schema", "operationId", "source", "target", "directoryIdentity", "device", "inode"} {
		if bytes.Count(data, []byte(`"`+key+`":`)) != 1 {
			t.Fatal("duplicate or absent field")
		}
	}
	bad := bytes.Replace(data, []byte(`"device":"1"`), []byte(`"device":"1","extra":true`), 1)
	if _, err := DecodeRejectedTarget(bad, value.Operation); err == nil {
		t.Fatal("unknown identity field admitted")
	}
	bad = bytes.Replace(data, []byte(`"version":`), []byte(`"extra":0,"version":`), 1)
	if _, err := DecodeRejectedTarget(bad, value.Operation); err == nil {
		t.Fatal("unknown build field admitted")
	}
	bad = bytes.Replace(data, []byte(`"version":`), []byte(`"version":"\ud800","extra":`), 1)
	if _, err := DecodeRejectedTarget(bad, value.Operation); !errors.Is(err, EncodingInvalid) {
		t.Fatal("invalid Unicode admitted")
	}
}

func TestRejectedTargetBytesOfReleasedHelpersAreRead(t *testing.T) {
	op := acceptedOperation()
	want := RejectedTarget{Operation: op, Device: "16777233", Inode: "987654321"}
	inOrder := func(b Build) string {
		return `{"digest":"` + b.Digest + `","version":"` + b.Version + `","buildId":"` + b.BuildID + `"}`
	}
	sorted := func(b Build) string {
		return `{"buildId":"` + b.BuildID + `","digest":"` + b.Digest + `","version":"` + b.Version + `"}`
	}
	identity := `"directoryIdentity":{"device":"16777233","inode":"987654321"}`
	helper := `{"schema":"farol.rejected-update-target/1","operationId":"` + op.ID + `","source":` + inOrder(op.Source) + `,"target":` + inOrder(op.Target) + `,` + identity + "}\n"
	python := `{` + identity + `,"operationId":"` + op.ID + `","schema":"farol.rejected-update-target/1","source":` + sorted(op.Source) + `,"target":` + sorted(op.Target) + "}\n"
	for _, written := range []string{helper, python} {
		if got, err := DecodeRejectedTarget([]byte(written), op); err != nil || *got != want {
			t.Fatalf("%+v, %v", got, err)
		}
		twice := strings.Replace(written, `"device":`, `"device":"1","device":`, 1)
		if got, err := DecodeRejectedTarget([]byte(twice), op); got != nil || !errors.Is(err, Invalid) {
			t.Fatalf("a repeated key was read: %+v, %v", got, err)
		}
	}
	if now, err := EncodeRejectedTarget(want); err != nil || string(now) != helper {
		t.Fatalf("the helper's bytes changed: %s, %v", now, err)
	}
}
