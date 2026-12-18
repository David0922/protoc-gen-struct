package testutil

import (
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

// NewField constructs a FieldDescriptorProto with the given name, tag number, type, and cardinality
//
// name: proto field name
// number: 1-based field tag number
// typ: protobuf field type enum
// repeated: true for LABEL_REPEATED, false for LABEL_OPTIONAL
//
// field: constructed field descriptor
func NewField(name string, number int32, typ descriptorpb.FieldDescriptorProto_Type, repeated bool) *descriptorpb.FieldDescriptorProto {
	label := descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL
	if repeated {
		label = descriptorpb.FieldDescriptorProto_LABEL_REPEATED
	}
	return &descriptorpb.FieldDescriptorProto{
		Name:   proto.String(name),
		Number: proto.Int32(number),
		Type:   typ.Enum(),
		Label:  label.Enum(),
	}
}

// NewStringField builds a string FieldDescriptorProto
//
// name: proto field name
// number: 1-based field tag number
// repeated: whether the field is repeated
//
// field: string field descriptor
func NewStringField(name string, number int32, repeated bool) *descriptorpb.FieldDescriptorProto {
	return NewField(name, number, descriptorpb.FieldDescriptorProto_TYPE_STRING, repeated)
}

// NewIntField builds an int32 FieldDescriptorProto
//
// name: proto field name
// number: 1-based field tag number
// repeated: whether the field is repeated
//
// field: int32 field descriptor
func NewIntField(name string, number int32, repeated bool) *descriptorpb.FieldDescriptorProto {
	return NewField(name, number, descriptorpb.FieldDescriptorProto_TYPE_INT32, repeated)
}

// NewMessageField builds a message-typed FieldDescriptorProto
//
// name: proto field name
// number: 1-based field tag number
// typeName: fully qualified proto message name
// repeated: whether the field is repeated
//
// field: message field descriptor
func NewMessageField(name string, number int32, typeName string, repeated bool) *descriptorpb.FieldDescriptorProto {
	f := NewField(name, number, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, repeated)
	f.TypeName = proto.String(typeName)
	return f
}

// NewMapEntry builds a synthetic map entry DescriptorProto
//
// name: entry message name (e.g. "LabelsEntry")
// keyField: map key field descriptor
// valField: map value field descriptor
//
// entry: DescriptorProto with map_entry option enabled
func NewMapEntry(name string, keyField, valField *descriptorpb.FieldDescriptorProto) *descriptorpb.DescriptorProto {
	entry := NewMessage(name, []*descriptorpb.FieldDescriptorProto{keyField, valField})
	entry.Options = &descriptorpb.MessageOptions{MapEntry: proto.Bool(true)}
	return entry
}

// Optional marks field as proto3 optional and returns it
//
// side effects:
// - mutates field.Proto3Optional and field.Label in place
//
// field: field descriptor to mark optional
//
// out: the modified field descriptor
func Optional(field *descriptorpb.FieldDescriptorProto) *descriptorpb.FieldDescriptorProto {
	field.Proto3Optional = proto.Bool(true)
	field.Label = descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum()
	return field
}

// InOneof assigns field to the oneof declaration at index and returns it
//
// side effects:
// - mutates field.OneofIndex in place
//
// field: field descriptor to place in a oneof
// index: 0-based index into the enclosing message's OneofDecl
//
// out: the modified field descriptor
func InOneof(field *descriptorpb.FieldDescriptorProto, index int32) *descriptorpb.FieldDescriptorProto {
	field.OneofIndex = proto.Int32(index)
	return field
}

// NewMessage builds a DescriptorProto with the given name and fields
//
// name: unqualified message name
// fields: message field descriptors
//
// msg: constructed message descriptor
func NewMessage(name string, fields []*descriptorpb.FieldDescriptorProto) *descriptorpb.DescriptorProto {
	return &descriptorpb.DescriptorProto{Name: proto.String(name), Field: fields}
}

// WithNested appends nested message descriptors to msg and returns it
//
// side effects:
// - appends to msg.NestedType in place
//
// msg: parent message descriptor
// nested: nested message descriptors to attach
//
// out: the modified parent message descriptor
func WithNested(msg *descriptorpb.DescriptorProto, nested ...*descriptorpb.DescriptorProto) *descriptorpb.DescriptorProto {
	msg.NestedType = append(msg.NestedType, nested...)
	return msg
}

// WithOneofDecl appends named oneof declarations to msg and returns it
//
// side effects:
// - appends to msg.OneofDecl in place
//
// msg: message descriptor to add oneof declarations to
// names: oneof names in declaration order
//
// out: the modified message descriptor
func WithOneofDecl(msg *descriptorpb.DescriptorProto, names ...string) *descriptorpb.DescriptorProto {
	for _, name := range names {
		msg.OneofDecl = append(msg.OneofDecl, &descriptorpb.OneofDescriptorProto{Name: proto.String(name)})
	}
	return msg
}

// NewFile builds a proto3 FileDescriptorProto with the given name, package, and top-level messages
//
// name: proto file path
// pkg: proto package name
// messages: top-level message descriptors
//
// file: constructed proto3 file descriptor
func NewFile(name, pkg string, messages []*descriptorpb.DescriptorProto) *descriptorpb.FileDescriptorProto {
	return &descriptorpb.FileDescriptorProto{
		Name:        proto.String(name),
		Package:     proto.String(pkg),
		MessageType: messages,
		Syntax:      proto.String("proto3"),
	}
}
