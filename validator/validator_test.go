package validator

import (
	"strings"
	"testing"

	"protoc-gen-struct/testutil"

	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/pluginpb"
)

// newRequest wraps file in a CodeGeneratorRequest requesting code generation for it
//
// file: proto file descriptor to request
//
// req: constructed CodeGeneratorRequest
func newRequest(file *descriptorpb.FileDescriptorProto) *pluginpb.CodeGeneratorRequest {
	return &pluginpb.CodeGeneratorRequest{
		FileToGenerate: []string{file.GetName()},
		ProtoFile:      []*descriptorpb.FileDescriptorProto{file},
	}
}

// TestValidateValidFiles verifies valid proto3 messages and proto3 optional fields pass validation
//
// t: test harness
func TestValidateValidFiles(t *testing.T) {
	optMsg := testutil.WithOneofDecl(
		testutil.NewMessage("M", []*descriptorpb.FieldDescriptorProto{
			testutil.InOneof(testutil.Optional(testutil.NewStringField("nickname", 1, false)), 0),
		}),
		"_nickname",
	)
	simple := testutil.NewMessage("Person", []*descriptorpb.FieldDescriptorProto{
		testutil.NewStringField("name", 1, false),
		testutil.NewIntField("age", 2, false),
	})
	file := testutil.NewFile("test.proto", "test", []*descriptorpb.DescriptorProto{simple, optMsg})
	if err := ValidateRequest(newRequest(file)); err != nil {
		t.Fatalf("ValidateRequest() unexpected error: %v", err)
	}
}

// TestValidateRejections verifies unsupported types, oneofs, cycles, non-proto3 syntax, and bool map keys are rejected
//
// t: test harness
func TestValidateRejections(t *testing.T) {
	proto2 := testutil.NewFile("test.proto", "test", []*descriptorpb.DescriptorProto{
		testutil.NewMessage("M", []*descriptorpb.FieldDescriptorProto{testutil.NewStringField("x", 1, false)}),
	})
	proto2.Syntax = nil

	boolMapMsg := testutil.WithNested(
		testutil.NewMessage("M", []*descriptorpb.FieldDescriptorProto{testutil.NewMessageField("b", 1, "test.M.BEntry", true)}),
		testutil.NewMapEntry("BEntry", testutil.NewField("key", 1, descriptorpb.FieldDescriptorProto_TYPE_BOOL, false), testutil.NewStringField("value", 2, false)),
	)

	tests := []struct {
		name    string
		file    *descriptorpb.FileDescriptorProto
		wantErr string
	}{
		{
			name: "nested bytes",
			file: testutil.NewFile("test.proto", "test", []*descriptorpb.DescriptorProto{
				testutil.WithNested(
					testutil.NewMessage("Outer", []*descriptorpb.FieldDescriptorProto{testutil.NewStringField("name", 1, false)}),
					testutil.NewMessage("Inner", []*descriptorpb.FieldDescriptorProto{testutil.NewField("data", 1, descriptorpb.FieldDescriptorProto_TYPE_BYTES, false)}),
				),
			}),
			wantErr: "test.Outer.Inner",
		},
		{
			name: "oneof",
			file: testutil.NewFile("test.proto", "test", []*descriptorpb.DescriptorProto{
				testutil.WithOneofDecl(
					testutil.NewMessage("M", []*descriptorpb.FieldDescriptorProto{
						testutil.InOneof(testutil.NewStringField("s", 1, false), 0),
						testutil.InOneof(testutil.NewIntField("i", 2, false), 0),
					}),
					"kind",
				),
			}),
			wantErr: "oneof kind",
		},
		{
			name: "circular dependency",
			file: testutil.NewFile("test.proto", "test", []*descriptorpb.DescriptorProto{
				testutil.NewMessage("A", []*descriptorpb.FieldDescriptorProto{testutil.NewMessageField("b", 1, "test.B", false)}),
				testutil.NewMessage("B", []*descriptorpb.FieldDescriptorProto{testutil.NewMessageField("a", 1, "test.A", false)}),
			}),
			wantErr: "circular dependency",
		},
		{
			name:    "non-proto3",
			file:    proto2,
			wantErr: "proto3",
		},
		{
			name:    "bool map key",
			file:    testutil.NewFile("test.proto", "test", []*descriptorpb.DescriptorProto{boolMapMsg}),
			wantErr: "map key type: bool",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateRequest(newRequest(tt.file))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateRequest() error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}
