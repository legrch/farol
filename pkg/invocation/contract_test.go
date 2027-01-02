package invocation

import (
	"context"
	"encoding/json"
	"testing"

	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

const (
	one     = descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL
	many    = descriptorpb.FieldDescriptorProto_LABEL_REPEATED
	text    = descriptorpb.FieldDescriptorProto_TYPE_STRING
	number  = descriptorpb.FieldDescriptorProto_TYPE_UINT64
	signed  = descriptorpb.FieldDescriptorProto_TYPE_INT64
	raw     = descriptorpb.FieldDescriptorProto_TYPE_BYTES
	message = descriptorpb.FieldDescriptorProto_TYPE_MESSAGE
)

// contract is a message with one field.
func contract(t *testing.T, label descriptorpb.FieldDescriptorProto_Label, kind descriptorpb.FieldDescriptorProto_Type, optional bool) protoreflect.MessageDescriptor {
	t.Helper()
	field := &descriptorpb.FieldDescriptorProto{
		Name:   proto.String("shown_field"),
		Number: proto.Int32(1),
		Label:  &label,
		Type:   &kind,
	}
	outer := &descriptorpb.DescriptorProto{
		Name:  proto.String("Outer"),
		Field: []*descriptorpb.FieldDescriptorProto{field},
	}
	if kind == message {
		field.TypeName = proto.String(".Inner")
	}
	if optional {
		field.Proto3Optional, field.OneofIndex = proto.Bool(true), proto.Int32(0)
		outer.OneofDecl = []*descriptorpb.OneofDescriptorProto{{Name: proto.String("_shown_field")}}
	}
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:        proto.String("one.proto"),
		Syntax:      proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{outer, {Name: proto.String("Inner")}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return file.Messages().ByName("Outer")
}

// A field stands for a member of the same name, type and presence, and for no
// other.
func TestAFieldFitsOnlyItsOwnMember(t *testing.T) {
	for name, test := range map[string]struct {
		field protoreflect.MessageDescriptor
		want  member
		fits  bool
	}{
		"a text": {contract(t, one, text, false), member{Type: "text"}, true},
		"an optional text": {contract(t, one, text, true), member{
			Type:     "text",
			Optional: true,
		}, true},
		"a text that may be missed": {contract(t, one, text, false), member{
			Type:     "text",
			Optional: true,
		}, false},
		"a text that may not": {contract(t, one, text, true), member{Type: "text"}, false},
		"a list":              {contract(t, many, text, false), member{Type: "text[]"}, true},
		"a list for one":      {contract(t, many, text, false), member{Type: "text"}, false},
		"one for a list":      {contract(t, one, text, false), member{Type: "text[]"}, false},
		"a list that may be missed": {contract(t, many, text, false), member{
			Type:     "text[]",
			Optional: true,
		}, false},
		"a decimal":              {contract(t, one, number, false), member{Type: "decimal"}, true},
		"a decimal below zero":   {contract(t, one, signed, false), member{Type: "decimal"}, false},
		"a decimal for a number": {contract(t, one, number, false), member{Type: "uint32"}, false},
		"raw JSON":               {contract(t, one, raw, false), member{Type: "json"}, true},
		"raw JSON that may be missed": {contract(t, one, raw, true), member{
			Type:     "json",
			Optional: true,
		}, true},
		"raw JSON for one that must": {contract(t, one, raw, true), member{Type: "json"}, false},
		"a list of raw JSON":         {contract(t, many, raw, false), member{Type: "json[]"}, true},
		"raw JSON as a text":         {contract(t, one, text, false), member{Type: "json"}, false},
		"a text as raw JSON":         {contract(t, one, raw, false), member{Type: "text"}, false},
		"a message":                  {contract(t, one, message, false), member{Type: "Empty"}, true},
		"a message that may be missed": {contract(t, one, message, false), member{
			Type:     "Empty",
			Optional: true,
		}, true},
		"messages":             {contract(t, many, message, false), member{Type: "Empty[]"}, true},
		"another message":      {contract(t, one, message, false), member{Type: "ChatOperationKey"}, false},
		"a message for a text": {contract(t, one, message, false), member{Type: "text"}, false},
	} {
		shapes["Test"] = shape{Fields: map[string]member{"shownField": test.want}}
		if fits(test.field, "Test") != test.fits {
			t.Error(name)
		}
	}
	shapes["Test"] = shape{Fields: map[string]member{"another": {Type: "text"}}}
	if fits(contract(t, one, text, false), "Test") {
		t.Error("another name")
	}
	delete(shapes, "Test")
	if fits(contract(t, one, text, false), "Test") || fits(contract(t, one, text, false), "Empty") {
		t.Error("no such member")
	}
}

// panics reports whether serve ends the program.
func panics(serve func()) (ended bool) {
	defer func() { ended = recover() != nil }()
	serve()
	return
}

// A method that answers another message is found before it runs, also where that
// message would fit.
func TestAMethodThatAnswersAnotherMessageIsNotServed(t *testing.T) {
	other := Call[wire.ChatOperationKey, *chatv1.OperationKey]{
		Request:  "ChatOperationKey",
		Response: "ChatOperationKey",
		Ended:    acknowledge.Ended,
	}
	service := &ledger{}
	method := opened(t, service)
	for name, served := range map[string]Served{
		"read":   other.Read(passed),
		"effect": other.Effect(passed),
		"once":   other.Once(func(string) error { return nil }, "repeated", passed),
	} {
		if !panics(func() { served(method) }) || service.calls != 0 {
			t.Error(name)
		}
	}
}

// A message that does not have the fields of its shape is served by nobody.
func TestAContractThatDoesNotFitIsNotServed(t *testing.T) {
	call := Call[wire.ChatOperationKey, *chatv1.OperationRecord]{
		Request:  "ChatOperationKey",
		Response: "ChatOperationKey",
		Ended:    acknowledge.Ended,
	}
	for name, serve := range map[string]func(){
		"read":   func() { call.Read(passed) },
		"effect": func() { call.Effect(passed) },
		"once":   func() { call.Once(func(string) error { return nil }, "repeated", passed) },
	} {
		if !panics(serve) {
			t.Error(name)
		}
	}
	call.Result = func(out *chatv1.OperationRecord) (any, error) {
		return wire.ChatOperationKey{OperationId: out.GetOperationId()}, nil
	}
	out, err := call.Effect(passed)(opened(t, &ledger{})).Handle(context.Background(), envelope.Request{
		OperationID: "operation",
		Body:        json.RawMessage(body),
	})
	if err != nil || string(out.Data) != body {
		t.Error(out, err)
	}
}

// A request may leave out what the method then finds empty, but the message has a
// field for everything the wire admits.
func TestARequestHasAFieldForEveryMember(t *testing.T) {
	for name, test := range map[string]struct {
		field protoreflect.MessageDescriptor
		want  map[string]member
		takes bool
	}{
		"a member": {contract(t, one, text, false), map[string]member{"shownField": {Type: "text"}}, true},
		"a member that may be missed": {contract(t, one, text, false), map[string]member{"shownField": {
			Type:     "text",
			Optional: true,
		}}, true},
		"no member":           {contract(t, one, text, false), nil, true},
		"another type":        {contract(t, one, text, false), map[string]member{"shownField": {Type: "boolean"}}, false},
		"a text for a number": {contract(t, one, signed, false), map[string]member{"shownField": {Type: "text"}}, false},
		"texts for numbers":   {contract(t, many, signed, false), map[string]member{"shownField": {Type: "text[]"}}, false},
		"another name": {contract(t, one, text, false), map[string]member{"another": {
			Type:     "text",
			Optional: true,
		}}, false},
		"a nested message":       {contract(t, one, message, false), map[string]member{"shownField": {Type: "Empty"}}, true},
		"another nested message": {contract(t, one, message, false), map[string]member{"shownField": {Type: "ChatOperationKey"}}, false},
	} {
		shapes["Test"] = shape{Fields: test.want}
		if takes(test.field, "Test") != test.takes {
			t.Error(name)
		}
	}
	delete(shapes, "Test")
	if takes(contract(t, one, text, false), "Test") {
		t.Error("no such shape")
	}
}

// Raw JSON reaches the field of a contract as its own bytes and leaves it so.
func TestRawJSONKeepsItsBytes(t *testing.T) {
	for _, held := range []string{`{"b":1e3,"a":["<&>",null,{"b":2}]}`, `null`, `"text"`, `0.10`, `[]`} {
		for _, test := range []struct {
			field protoreflect.MessageDescriptor
			kind  string
			body  string
		}{
			{contract(t, one, raw, false), "json", `{"shownField":` + held + `}`},
			{contract(t, many, raw, false), "json[]", `{"shownField":[` + held + `,` + held + `]}`},
		} {
			shapes["Test"], embeds["Test"] = shape{Fields: map[string]member{"shownField": {Type: test.kind}}}, true
			body, err := carried("Test", json.RawMessage(test.body))
			if err != nil {
				t.Fatal(held, err)
			}
			in := dynamicpb.NewMessage(test.field)
			if err = protojson.Unmarshal(body, in); err != nil {
				t.Fatal(held, err)
			}
			got := in.Get(test.field.Fields().ByName("shown_field"))
			if test.kind == "json[]" {
				got = got.List().Get(1)
			}
			if string(got.Bytes()) != held {
				t.Errorf("%s arrived as %s", held, got.Bytes())
			}
			if body, err = protojson.Marshal(in); err != nil {
				t.Fatal(held, err)
			}
			if body, err = shown("Test", body); err != nil || string(body) != test.body {
				t.Errorf("%s left as %s: %v", test.body, body, err)
			}
		}
	}
	delete(shapes, "Test")
	delete(embeds, "Test")
}

// Raw JSON is found below a list of messages, and nothing beside it changes.
func TestRawJSONIsFoundBelowItsShape(t *testing.T) {
	frames := `{"frames":[{"sequence":"1","kind":"<a>","data":{"b":1}},{"sequence":"2","kind":"b","data":[]}]}`
	want := `{"frames":[{"sequence":"1","kind":"<a>","data":"eyJiIjoxfQ=="},{"sequence":"2","kind":"b","data":"W10="}]}`
	got, err := carried("ChatFrames", json.RawMessage(frames))
	if err != nil || string(got) != want {
		t.Fatal(string(got), err)
	}
	if got, err = shown("ChatFrames", got); err != nil || string(got) != frames {
		t.Fatal(string(got), err)
	}
	for name, broken := range map[string]string{
		"no object": ``,
		"cut":       `{"frames":[{"data":`,
		"no base64": `{"frames":[{"data":"*"}]}`,
		// Bytes that are no JSON value of their own: nothing, and one more member.
		"empty":         `{"frames":[{"data":""}]}`,
		"a member more": `{"frames":[{"data":"MSwia2luZCI6Im90aGVyIg=="}]}`,
	} {
		if _, err = shown("ChatFrames", json.RawMessage(broken)); err == nil {
			t.Error(name)
		}
	}
	// A shape without raw JSON is left alone.
	if got, err = carried("ChatOperationKey", json.RawMessage(` {} `)); err != nil || string(got) != ` {} ` {
		t.Error(string(got), err)
	}
}

// A method whose request lacks a member of the wire is found before it runs.
func TestAMethodThatTakesAnotherRequestIsNotServed(t *testing.T) {
	other := Call[wire.ChatEventsRequest, *chatv1.OperationRecord]{
		Request:  "ChatEventsRequest",
		Response: "ChatOperationRecord",
		Result:   func(*chatv1.OperationRecord) (any, error) { return nil, nil },
	}
	service := &ledger{}
	if !panics(func() { other.Read(passed)(opened(t, service)) }) || !panics(func() { other.MustFit(opened(t, service)) }) || service.calls != 0 {
		t.Error("served")
	}
	acknowledge.MustFit(opened(t, service))
}
