package handoff

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestHandoffCopyOwnsEveryMutableValue(t *testing.T) {
	exit := 0
	original := Record{
		Receipt:     journal.RetirementReceipt{Write: journal.RetirementWrite{Turns: []journal.RetirementTurn{{ReleasedRevision: 5}}}},
		ACK:         &ACK{Publication: Publication{HandoffID: "acknowledged"}},
		Terminal:    &Terminal{ExitCode: &exit},
		Consumption: &Consumption{AttemptID: "attempt"},
	}
	copied := CopyRecord(original)
	if !reflect.DeepEqual(original, copied) {
		t.Fatal("copy differs from original")
	}
	copied.Receipt.Write.Turns[0].ReleasedRevision = 6
	copied.ACK.Publication.HandoffID = "changed"
	*copied.Terminal.ExitCode = 7
	copied.Consumption.AttemptID = "changed"
	if original.Receipt.Write.Turns[0].ReleasedRevision != 5 || original.ACK.Publication.HandoffID != "acknowledged" || exit != 0 || original.Consumption.AttemptID != "attempt" {
		t.Fatal("copy shares mutable storage")
	}
	if empty := CopyRecord(Record{}); empty.ACK != nil || empty.Terminal != nil || empty.Consumption != nil {
		t.Fatal("copy invented an absent step")
	}
}

// filledRecord gives every leaf of a record its own non-zero value, in one
// fixed order, so two of them are equal and share nothing.
func filledRecord() Record {
	var r Record
	n := 0
	var fill func(reflect.Value)
	fill = func(v reflect.Value) {
		n++
		switch v.Kind() {
		case reflect.Pointer:
			v.Set(reflect.New(v.Type().Elem()))
			fill(v.Elem())
		case reflect.Slice:
			v.Set(reflect.MakeSlice(v.Type(), 2, 2))
			fill(v.Index(0))
			fill(v.Index(1))
		case reflect.Array:
			for i := range v.Len() {
				fill(v.Index(i))
			}
		case reflect.Struct:
			for i := range v.NumField() {
				fill(v.Field(i))
			}
		case reflect.String:
			v.SetString(fmt.Sprintf("value-%d", n))
		case reflect.Int:
			v.SetInt(int64(n))
		case reflect.Uint8, reflect.Uint32, reflect.Uint64:
			v.SetUint(uint64(n % 200))
		case reflect.Bool:
			v.SetBool(true)
		default:
			panic(v.Kind())
		}
	}
	fill(reflect.ValueOf(&r).Elem())
	return r
}

// changes lists every single change of one record: each leaf altered, each
// optional part removed and each list shortened.
func changes(v reflect.Value, path string, out *[]func(), names *[]string) {
	add := func(name string, f func()) { *names, *out = append(*names, name), append(*out, f) }
	switch v.Kind() {
	case reflect.Pointer:
		add(path+" removed", func() { v.SetZero() })
		changes(v.Elem(), path, out, names)
	case reflect.Slice:
		add(path+" shortened", func() { v.Set(v.Slice(0, v.Len()-1)) })
		add(path+" removed", func() { v.SetZero() })
		for i := range v.Len() {
			changes(v.Index(i), fmt.Sprintf("%s[%d]", path, i), out, names)
		}
	case reflect.Array:
		for i := range v.Len() {
			changes(v.Index(i), fmt.Sprintf("%s[%d]", path, i), out, names)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			changes(v.Field(i), path+"."+v.Type().Field(i).Name, out, names)
		}
	case reflect.String:
		add(path, func() { v.SetString(v.String() + "x") })
	case reflect.Int:
		add(path, func() { v.SetInt(v.Int() + 1) })
	case reflect.Uint8, reflect.Uint32, reflect.Uint64:
		add(path, func() { v.SetUint(v.Uint() ^ 1) })
	case reflect.Bool:
		add(path, func() { v.SetBool(!v.Bool()) })
	default:
		panic(v.Kind())
	}
}

// A published reply is accepted only as the whole admitted record.
func TestSameRecordComparesEveryValue(t *testing.T) {
	a := filledRecord()
	if !SameRecord(a, filledRecord()) || !SameRecord(Record{}, Record{}) {
		t.Fatal("equal records differ")
	}
	count := 0
	for n := 0; ; n++ {
		b := filledRecord()
		var apply []func()
		var names []string
		changes(reflect.ValueOf(&b).Elem(), "Record", &apply, &names)
		if n == len(apply) {
			count = n
			break
		}
		apply[n]()
		if SameRecord(a, b) || SameRecord(b, a) {
			t.Errorf("%s: not compared", names[n])
		}
	}
	if count < 100 {
		t.Fatal("too few changes", count)
	}
	listed, empty := Record{}, Record{}
	empty.Receipt.Write.Turns = []journal.RetirementTurn{}
	if SameRecord(listed, empty) || !SameRecord(empty, empty) {
		t.Fatal("an absent turn list equals an empty one")
	}
}
