package validator

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/pluginpb"
)

// validation holds indexed message descriptors and DFS visit state (0=unvisited, 1=in-progress, 2=done)
type validation struct {
	messages map[string]*descriptorpb.DescriptorProto
	state    map[string]int
}

// ValidateRequest validates all requested proto files for proto3 syntax, supported field types, and acyclic references
//
// req: protoc CodeGeneratorRequest to validate
//
// error: non-proto3 syntax, unsupported field/map/oneof type, unresolved message, or circular dependency
func ValidateRequest(req *pluginpb.CodeGeneratorRequest) error {
	messages := make(map[string]*descriptorpb.DescriptorProto)
	for _, f := range req.ProtoFile {
		_ = walkMessages(f, func(msg *descriptorpb.DescriptorProto, fullName string) error {
			messages[fullName] = msg
			return nil
		})
	}

	v := &validation{messages: messages, state: make(map[string]int, len(messages))}
	for _, f := range req.ProtoFile {
		if !slices.Contains(req.FileToGenerate, f.GetName()) {
			continue
		}
		if syntax := f.GetSyntax(); syntax != "proto3" {
			if syntax == "" {
				syntax = "proto2"
			}
			return fmt.Errorf("%s declares syntax %q: only proto3 is supported", f.GetName(), syntax)
		}
		if err := walkMessages(f, func(msg *descriptorpb.DescriptorProto, fullName string) error {
			if err := v.validateMessage(msg, fullName); err != nil {
				return fmt.Errorf("in message %s: %w", fullName, err)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// walkMessages visits every top-level and nested message in f with its fully qualified proto name
//
// f: proto file descriptor to traverse
// fn: callback invoked on each message and its fully qualified name
//
// error: first non-nil error returned by fn
func walkMessages(f *descriptorpb.FileDescriptorProto, fn func(*descriptorpb.DescriptorProto, string) error) error {
	prefix := ""
	if f.GetPackage() != "" {
		prefix = f.GetPackage() + "."
	}
	var walk func(msg *descriptorpb.DescriptorProto, fullName string) error
	walk = func(msg *descriptorpb.DescriptorProto, fullName string) error {
		if err := fn(msg, fullName); err != nil {
			return err
		}
		for _, nested := range msg.NestedType {
			if err := walk(nested, fullName+"."+nested.GetName()); err != nil {
				return err
			}
		}
		return nil
	}
	for _, msg := range f.MessageType {
		if err := walk(msg, prefix+msg.GetName()); err != nil {
			return err
		}
	}
	return nil
}

// validateMessage checks all fields of msg using three-color DFS to detect circular dependencies
//
// side effects:
// - updates v.state[fullName] as visiting progresses
//
// msg: message descriptor to validate
// fullName: fully qualified proto name of msg
//
// error: circular dependency or invalid field error
func (v *validation) validateMessage(msg *descriptorpb.DescriptorProto, fullName string) error {
	if v.state[fullName] == 1 {
		return fmt.Errorf("circular dependency detected: %s", fullName)
	}
	if v.state[fullName] == 2 {
		return nil
	}

	v.state[fullName] = 1
	for _, field := range msg.Field {
		if err := v.validateField(field, msg); err != nil {
			return fmt.Errorf("in field %s: %w", field.GetName(), err)
		}
	}
	v.state[fullName] = 2
	return nil
}

// validateField rejects unsupported field constructs (non-synthetic oneof, enum, bytes, group, bool map key) and recursively validates referenced messages
//
// side effects:
// - updates v.state when recursing into referenced message types
//
// field: field descriptor to check
// msg: enclosing message descriptor, used to look up oneof names
//
// error: unsupported oneof, unsupported field/map key type, missing referenced message, or cycle in referenced message
func (v *validation) validateField(field *descriptorpb.FieldDescriptorProto, msg *descriptorpb.DescriptorProto) error {
	if field.OneofIndex != nil && !field.GetProto3Optional() {
		return fmt.Errorf("unsupported oneof: field belongs to oneof %s", msg.OneofDecl[field.GetOneofIndex()].GetName())
	}

	switch field.GetType() {
	case descriptorpb.FieldDescriptorProto_TYPE_BOOL,
		descriptorpb.FieldDescriptorProto_TYPE_INT32, descriptorpb.FieldDescriptorProto_TYPE_INT64,
		descriptorpb.FieldDescriptorProto_TYPE_UINT32, descriptorpb.FieldDescriptorProto_TYPE_UINT64,
		descriptorpb.FieldDescriptorProto_TYPE_SINT32, descriptorpb.FieldDescriptorProto_TYPE_SINT64,
		descriptorpb.FieldDescriptorProto_TYPE_FIXED32, descriptorpb.FieldDescriptorProto_TYPE_FIXED64,
		descriptorpb.FieldDescriptorProto_TYPE_SFIXED32, descriptorpb.FieldDescriptorProto_TYPE_SFIXED64,
		descriptorpb.FieldDescriptorProto_TYPE_FLOAT, descriptorpb.FieldDescriptorProto_TYPE_DOUBLE,
		descriptorpb.FieldDescriptorProto_TYPE_STRING:
		return nil

	case descriptorpb.FieldDescriptorProto_TYPE_MESSAGE:
		typeName := strings.TrimPrefix(field.GetTypeName(), ".")
		ref, ok := v.messages[typeName]
		if !ok {
			return fmt.Errorf("referenced message type not found: %s", typeName)
		}
		if ref.GetOptions().GetMapEntry() && len(ref.Field) > 0 && ref.Field[0].GetType() == descriptorpb.FieldDescriptorProto_TYPE_BOOL {
			return fmt.Errorf("unsupported map key type: bool")
		}
		return v.validateMessage(ref, typeName)

	default:
		return fmt.Errorf("unsupported field type: %v", field.GetType())
	}
}
