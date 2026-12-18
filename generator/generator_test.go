package generator

import (
	"strings"
	"testing"

	"protoc-gen-struct/generator/language"
	"protoc-gen-struct/testutil"

	"google.golang.org/protobuf/types/descriptorpb"
)

// TestGenerateAllLanguagesAndHeaders verifies output paths, headers, and code generation for all supported languages
//
// t: test harness
func TestGenerateAllLanguagesAndHeaders(t *testing.T) {
	file := testutil.NewFile("path/to/test.proto", "testpkg", []*descriptorpb.DescriptorProto{
		testutil.NewMessage("Person", []*descriptorpb.FieldDescriptorProto{
			testutil.NewStringField("name", 1, false),
			testutil.NewIntField("age", 2, false),
		}),
	})

	tests := []struct {
		lang, wantFile, wantHeader, wantBody string
	}{
		{"go", "path/to/test.go", "// " + generatedHeader, "package testpkg"},
		{"c++", "path/to/test.h", "// " + generatedHeader, "namespace testpkg"},
		{"cpp", "path/to/test.h", "// " + generatedHeader, "namespace testpkg"},
		{"python", "path/to/test.py", "# " + generatedHeader, "@dataclass"},
		{"typescript", "path/to/test.ts", "// " + generatedHeader, "interface Person"},
		{"ts", "path/to/test.ts", "// " + generatedHeader, "interface Person"},
	}
	for _, tt := range tests {
		t.Run(tt.lang, func(t *testing.T) {
			content, filename, err := Generate(file, language.NewTypeRegistry([]*descriptorpb.FileDescriptorProto{file}, []string{file.GetName()}), tt.lang)
			if err != nil {
				t.Fatalf("Generate() error = %v", err)
			}
			if filename != tt.wantFile {
				t.Errorf("filename = %q, want %q", filename, tt.wantFile)
			}
			if !strings.HasPrefix(content, tt.wantHeader+"\n\n") {
				t.Errorf("content missing header %q", tt.wantHeader)
			}
			if !strings.Contains(content, tt.wantBody) {
				t.Errorf("content missing %q", tt.wantBody)
			}
		})
	}
}

// TestGenerateUnsupportedLanguage verifies Generate rejects unknown target languages
//
// t: test harness
func TestGenerateUnsupportedLanguage(t *testing.T) {
	file := testutil.NewFile("test.proto", "testpkg", []*descriptorpb.DescriptorProto{
		testutil.NewMessage("Person", []*descriptorpb.FieldDescriptorProto{testutil.NewStringField("name", 1, false)}),
	})
	_, _, err := Generate(file, language.NewTypeRegistry([]*descriptorpb.FileDescriptorProto{file}, []string{file.GetName()}), "rust")
	if err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Errorf("Generate(rust) error = %v, want unsupported error", err)
	}
}
