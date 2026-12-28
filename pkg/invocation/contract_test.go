package invocation

import (
	"context"
	"encoding/json"
	"testing"

	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

const (
	one     = descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL
	many    = descriptorpb.FieldDescriptorProto_LABEL_REPEATED
	text    = descriptorpb.FieldDescriptorProto_TYPE_STRING
	number  = descriptorpb.FieldDescriptorProto_TYPE_UINT64
	signed  = descriptorpb.FieldDescriptorProto_TYPE_INT64
	message = descriptorpb.FieldDescriptorProto_TYPE_MESSAGE
)

// contract is a message with one field.
func contract(t *testing.T, label descriptorpb.FieldDescriptorProto_Label, kind descriptorpb.FieldDescriptorProto_Type, optional bool) protoreflect.MessageDescriptor {
	t.Helper()
	field := &descriptorpb.FieldDescriptorProto{Name: proto.String("shown_field"), Number: proto.Int32(1), Label: &label, Type: &kind}
	outer := &descriptorpb.DescriptorProto{Name: proto.String("Outer"), Field: []*descriptorpb.FieldDescriptorProto{field}}
	if kind == message {
		field.TypeName = proto.String(".Inner")
	}
	if optional {
		field.Proto3Optional, field.OneofIndex = proto.Bool(true), proto.Int32(0)
		outer.OneofDecl = []*descriptorpb.OneofDescriptorProto{{Name: proto.String("_shown_field")}}
	}
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name: proto.String("one.proto"), Syntax: proto.String("proto3"),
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
		"a text":                       {contract(t, one, text, false), member{Type: "text"}, true},
		"an optional text":             {contract(t, one, text, true), member{Type: "text", Optional: true}, true},
		"a text that may be missed":    {contract(t, one, text, false), member{Type: "text", Optional: true}, false},
		"a text that may not":          {contract(t, one, text, true), member{Type: "text"}, false},
		"a list":                       {contract(t, many, text, false), member{Type: "text[]"}, true},
		"a list for one":               {contract(t, many, text, false), member{Type: "text"}, false},
		"one for a list":               {contract(t, one, text, false), member{Type: "text[]"}, false},
		"a list that may be missed":    {contract(t, many, text, false), member{Type: "text[]", Optional: true}, false},
		"a decimal":                    {contract(t, one, number, false), member{Type: "decimal"}, true},
		"a decimal below zero":         {contract(t, one, signed, false), member{Type: "decimal"}, false},
		"a decimal for a number":       {contract(t, one, number, false), member{Type: "uint32"}, false},
		"raw JSON":                     {contract(t, one, text, false), member{Type: "json"}, false},
		"a message":                    {contract(t, one, message, false), member{Type: "Empty"}, true},
		"a message that may be missed": {contract(t, one, message, false), member{Type: "Empty", Optional: true}, true},
		"messages":                     {contract(t, many, message, false), member{Type: "Empty[]"}, true},
		"another message":              {contract(t, one, message, false), member{Type: "ChatOperationKey"}, false},
		"a message for a text":         {contract(t, one, message, false), member{Type: "text"}, false},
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
	other := Call[wire.ChatOperationKey, *chatv1.OperationKey]{Request: "ChatOperationKey", Response: "ChatOperationKey", Ended: acknowledge.Ended}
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
	call := Call[wire.ChatOperationKey, *chatv1.OperationRecord]{Request: "ChatOperationKey", Response: "ChatOperationKey", Ended: acknowledge.Ended}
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
	out, err := call.Effect(passed)(opened(t, &ledger{})).Handle(context.Background(), envelope.Request{OperationID: "operation", Body: json.RawMessage(body)})
	if err != nil || string(out.Data) != body {
		t.Error(out, err)
	}
}
