package language

import (
	"testing"

	"protoc-gen-struct/testutil"

	"google.golang.org/protobuf/types/descriptorpb"
)

// TestSnakeToTitleCase verifies snake_case to TitleCase conversion
//
// t: test harness
func TestSnakeToTitleCase(t *testing.T) {
	tests := []struct{ in, want string }{
		{"first_name", "FirstName"},
		{"first", "First"},
		{"first_second_third", "FirstSecondThird"},
		{"a_b_c", "ABC"},
	}
	for _, tt := range tests {
		if got := SnakeToTitleCase(tt.in); got != tt.want {
			t.Errorf("SnakeToTitleCase(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestGetMessageFieldsAndOptional verifies field extraction and proto3_optional detection
//
// t: test harness
func TestGetMessageFieldsAndOptional(t *testing.T) {
	registry := NewTypeRegistry(nil, nil)
	msg := testutil.NewMessage("Person", []*descriptorpb.FieldDescriptorProto{
		testutil.NewStringField("name", 1, false),
		testutil.Optional(testutil.NewStringField("nickname", 2, false)),
		testutil.NewStringField("tags", 3, true),
		testutil.NewMessageField("address", 4, "testpkg.Address", false),
		testutil.Optional(testutil.NewMessageField("home", 5, "testpkg.Address", false)),
	})
	fields := GetMessageFields(msg, registry)
	wantOpt := []bool{false, true, false, false, true}
	if len(fields) != len(wantOpt) {
		t.Fatalf("got %d fields, want %d", len(fields), len(wantOpt))
	}
	for i, want := range wantOpt {
		if fields[i].IsOptional != want {
			t.Errorf("field %q IsOptional = %v, want %v", fields[i].Name, fields[i].IsOptional, want)
		}
	}
}
