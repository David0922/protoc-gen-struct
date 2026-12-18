package language

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"protoc-gen-struct/testutil"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

// newGen constructs a language Generator for lang backed by registry
//
// lang: target language key (go, c++, python, typescript)
// registry: TypeRegistry for type resolution
//
// gen: configured Generator
func newGen(lang string, registry *TypeRegistry) Generator {
	switch lang {
	case "go":
		return NewGoGenerator(registry)
	case "c++":
		return NewCppGenerator(registry)
	case "python":
		return NewPythonGenerator(registry)
	default:
		return NewTypescriptGenerator(registry)
	}
}

// genCode runs the target language generator on file with optional extra dependency files and fails the test on error
//
// side effects:
// - fails test via t.Fatalf on generation error
//
// t: test harness
// lang: target language key
// file: primary proto file to generate
// extra: additional imported proto files also marked as generated
//
// code: generated source code
func genCode(t *testing.T, lang string, file *descriptorpb.FileDescriptorProto, extra ...*descriptorpb.FileDescriptorProto) string {
	t.Helper()
	all := append([]*descriptorpb.FileDescriptorProto{file}, extra...)
	names := make([]string, len(all))
	for i, f := range all {
		names[i] = f.GetName()
	}
	code, err := newGen(lang, NewTypeRegistry(all, names)).Generate(file)
	if err != nil {
		t.Fatalf("Generate(%s) error = %v", lang, err)
	}
	return code
}

// assertContains reports a test error for every substring in wants missing from code
//
// side effects:
// - records test errors on t
//
// t: test harness
// code: generated source code to inspect
// wants: required substrings
func assertContains(t *testing.T, code string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(code, want) {
			t.Errorf("generated code missing %q:\n%s", want, code)
		}
	}
}

// assertNotContains reports a test error for every substring in unwants found in code
//
// side effects:
// - records test errors on t
//
// t: test harness
// code: generated source code to inspect
// unwants: forbidden substrings
func assertNotContains(t *testing.T, code string, unwants ...string) {
	t.Helper()
	for _, unwant := range unwants {
		if strings.Contains(code, unwant) {
			t.Errorf("generated code unexpectedly contains %q:\n%s", unwant, code)
		}
	}
}

// TestBasicGeneratorsAndOptionalFields verifies struct/class/interface generation and proto3 optional handling across all languages
//
// t: test harness
func TestBasicGeneratorsAndOptionalFields(t *testing.T) {
	file := testutil.NewFile("test.proto", "testpkg", []*descriptorpb.DescriptorProto{
		testutil.NewMessage("Person", []*descriptorpb.FieldDescriptorProto{
			testutil.NewStringField("first_name", 1, false),
			testutil.Optional(testutil.NewStringField("nickname", 2, false)),
			testutil.Optional(testutil.NewIntField("age", 3, false)),
		}),
	})

	tests := []struct {
		lang    string
		wants   []string
		unwants []string
	}{
		{
			lang: "go",
			wants: []string{
				"package testpkg",
				"\"encoding/json/v2\"",
				"type Person struct",
				"FirstName string `json:\"first_name\" yaml:\"first_name\"`",
				"Nickname *string `json:\"nickname,omitzero\" yaml:\"nickname,omitempty\"`",
				"Age *int32 `json:\"age,omitzero\" yaml:\"age,omitempty\"`",
				"func (x *Person) FromJSON(data []byte) error {\n\t*x = Person{}\n\treturn json.Unmarshal(data, x)\n}",
				"func (x *Person) FromYAML(data []byte) error {\n\t*x = Person{}\n\treturn yaml.Unmarshal(data, x)\n}",
			},
		},
		{
			lang: "c++",
			wants: []string{
				"#ifndef PROTO_TEST_",
				"#include <cstdint>",
				"#include <optional>",
				"#include <string_view>",
				"#include <utility>",
				"namespace testpkg",
				"struct Person",
				"std::string first_name;",
				"std::optional<std::string> nickname;",
				"std::optional<int32_t> age;",
				"if (this->nickname.has_value()) {",
				`node["nickname"].as<std::string>();`,
			},
			unwants: []string{"as<std::optional<"},
		},
		{
			lang: "python",
			wants: []string{
				"from dataclasses import dataclass",
				"@dataclass",
				"class Person:",
				"first_name: str = \"\"\n",
				"nickname: str | None = None",
				"age: int | None = None",
				`first_name=data.get("first_name") if data.get("first_name") is not None else "",`,
				`nickname=data.get("nickname"),`,
			},
		},
		{
			lang: "typescript",
			wants: []string{
				"interface Person",
				"first_name: string;",
				"nickname?: string;",
				"age?: number;",
				"namespace Person",
				"export function toJSON(",
			},
			unwants: []string{"firstName"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.lang, func(t *testing.T) {
			code := genCode(t, tt.lang, file)
			assertContains(t, code, tt.wants...)
			assertNotContains(t, code, tt.unwants...)
		})
	}
}

// TestEmptyProtoEmitsNoUnusedImports verifies an empty proto file emits no serialization imports in any language
//
// t: test harness
func TestEmptyProtoEmitsNoUnusedImports(t *testing.T) {
	file := testutil.NewFile("empty.proto", "testpkg", nil)
	assertNotContains(t, genCode(t, "go", file), "import (")
	assertNotContains(t, genCode(t, "c++", file), "#include")
	assertNotContains(t, genCode(t, "python", file), "import ")
	assertNotContains(t, genCode(t, "typescript", file), "import ")
}

// TestNestedAndTopologicalOrdering verifies nested message flattening and dependency-first ordering
//
// t: test harness
func TestNestedAndTopologicalOrdering(t *testing.T) {
	file := testutil.NewFile("test.proto", "testpkg", []*descriptorpb.DescriptorProto{
		testutil.WithNested(
			testutil.NewMessage("User", []*descriptorpb.FieldDescriptorProto{
				testutil.NewMessageField("inner", 1, "testpkg.User.Inner", false),
			}),
			testutil.NewMessage("Inner", []*descriptorpb.FieldDescriptorProto{
				testutil.NewStringField("x", 1, false),
			}),
		),
		testutil.WithNested(
			testutil.NewMessage("Other", []*descriptorpb.FieldDescriptorProto{
				testutil.NewMessageField("inner", 1, "testpkg.Other.Inner", false),
			}),
			testutil.NewMessage("Inner", []*descriptorpb.FieldDescriptorProto{
				testutil.NewIntField("y", 1, false),
			}),
		),
	})

	for _, tt := range []struct {
		lang     string
		declares []string
	}{
		{"go", []string{"type User_Inner struct", "type Other_Inner struct"}},
		{"c++", []string{"struct User_Inner {", "struct Other_Inner {"}},
		{"python", []string{"class User_Inner:", "class Other_Inner:"}},
		{"typescript", []string{"interface User_Inner {", "interface Other_Inner {"}},
	} {
		t.Run(tt.lang, func(t *testing.T) {
			code := genCode(t, tt.lang, file)
			for _, d := range tt.declares {
				if strings.Count(code, d) != 1 {
					t.Errorf("want 1 %q, got %d", d, strings.Count(code, d))
				}
			}
		})
	}

	// dependency ordering: Value must precede Holder for map values and C++ struct layout
	orderFile := testutil.NewFile("test.proto", "testpkg", []*descriptorpb.DescriptorProto{
		testutil.WithNested(
			testutil.NewMessage("Holder", []*descriptorpb.FieldDescriptorProto{
				testutil.NewMessageField("values", 1, "testpkg.Holder.ValuesEntry", true),
			}),
			testutil.NewMapEntry("ValuesEntry", testutil.NewStringField("key", 1, false), testutil.NewMessageField("value", 2, "testpkg.Value", false)),
		),
		testutil.NewMessage("Value", []*descriptorpb.FieldDescriptorProto{testutil.NewStringField("v", 1, false)}),
	})
	var names []string
	for _, msg := range CollectMessages(orderFile) {
		names = append(names, msg.TypeName)
	}
	if !slices.Equal(names, []string{"Value", "Holder"}) {
		t.Errorf("CollectMessages() = %v, want [Value Holder]", names)
	}
	cppCode := genCode(t, "c++", orderFile)
	if strings.Index(cppCode, "struct Value {") > strings.Index(cppCode, "struct Holder {") {
		t.Error("struct Value must be defined before struct Holder")
	}
}

// TestCppConvertersScalarsAndReset verifies C++ JSON/YAML converters, scalar zero-initialization, and full-load resets
//
// t: test harness
func TestCppConvertersScalarsAndReset(t *testing.T) {
	file := testutil.NewFile("test.proto", "testpkg", []*descriptorpb.DescriptorProto{
		testutil.NewMessage("Address", []*descriptorpb.FieldDescriptorProto{testutil.NewStringField("city", 1, false)}),
		testutil.NewMessage("Person", []*descriptorpb.FieldDescriptorProto{
			testutil.NewStringField("name", 1, false),
			testutil.NewIntField("age", 2, false),
			testutil.NewField("active", 3, descriptorpb.FieldDescriptorProto_TYPE_BOOL, false),
			testutil.NewField("score", 4, descriptorpb.FieldDescriptorProto_TYPE_FLOAT, false),
			testutil.NewMessageField("address", 5, "testpkg.Address", false),
			testutil.Optional(testutil.NewStringField("nickname", 6, false)),
			testutil.NewStringField("tags", 7, true),
		}),
	})
	code := genCode(t, "c++", file)
	assertContains(t, code,
		"inline void to_json(nlohmann::json& j, const Address& value) {",
		"inline void from_json(const nlohmann::json& j, Address& value) {",
		"struct convert<::testpkg::Address> {",
		"inline Node convert<::testpkg::Address>::encode(",
		"inline bool convert<::testpkg::Address>::decode(",
		"int32_t age = 0;",
		"bool active = false;",
		"float score = 0.0f;",
		"std::string name;",
		"std::vector<std::string> tags;",
		"*this = Person{};",
		`if (j.contains("name") && !j["name"].is_null()) {`,
		`if (node["name"] && !node["name"].IsNull()) {`,
	)
	if strings.Index(code, "inline void to_json(nlohmann::json& j, const Address& value) {") > strings.Index(code, "struct Person {") {
		t.Error("nlohmann converters for Address must be defined before Person")
	}
}

// TestPythonSerializationAndEmptyMessage verifies Python to_dict/from_dict nested serialization and empty message support
//
// t: test harness
func TestPythonSerializationAndEmptyMessage(t *testing.T) {
	file := testutil.NewFile("test.proto", "testpkg", []*descriptorpb.DescriptorProto{
		testutil.NewMessage("Address", []*descriptorpb.FieldDescriptorProto{testutil.NewStringField("city", 1, false)}),
		testutil.NewMessage("Person", []*descriptorpb.FieldDescriptorProto{
			testutil.NewMessageField("address", 1, "testpkg.Address", false),
			testutil.NewMessageField("tags", 2, "testpkg.Address", true),
		}),
		testutil.NewMessage("Empty", nil),
	})
	code := genCode(t, "python", file)
	assertContains(t, code,
		`address: Address = field(default_factory=lambda: Address())`,
		`tags: List[Address] = field(default_factory=lambda: [])`,
		`data["address"] = self.address.to_dict()`,
		`data["tags"] = [item.to_dict() for item in self.tags]`,
		"return json.dumps(self.to_dict())",
		"result: str = yaml.safe_dump(self.to_dict())",
		"parsed: Dict[str, Any] | None = yaml.safe_load(data)",
		`Address.from_dict(data.get("address"))`,
		"data = data or {}",
		"class Empty:",
	)
	assertNotContains(t, code, "self.__dict__")
}

// TestTypescriptFromObjectDefaults verifies TypeScript fromObject defaults and optional-property presence checks
//
// t: test harness
func TestTypescriptFromObjectDefaults(t *testing.T) {
	file := testutil.NewFile("test.proto", "testpkg", []*descriptorpb.DescriptorProto{
		testutil.NewMessage("Address", []*descriptorpb.FieldDescriptorProto{testutil.NewStringField("city", 1, false)}),
		testutil.NewMessage("Person", []*descriptorpb.FieldDescriptorProto{
			testutil.NewStringField("name", 1, false),
			testutil.NewIntField("age", 2, false),
			testutil.NewStringField("tags", 3, true),
			testutil.NewMessageField("address", 4, "testpkg.Address", false),
			testutil.Optional(testutil.NewStringField("nickname", 5, false)),
		}),
	})
	code := genCode(t, "typescript", file)
	assertContains(t, code,
		"export function fromObject(data: unknown): Person {",
		`name: ((source["name"] ?? "") as string),`,
		`age: ((source["age"] ?? 0) as number),`,
		`tags: ((source["tags"] ?? []) as string[]),`,
		`address: Address.fromObject(source["address"]),`,
		"return fromObject(JSON.parse(data));",
		"return fromObject(yaml.parse(data));",
		`if (source["nickname"] !== undefined && source["nickname"] !== null) {`,
	)
	assertNotContains(t, code, "return JSON.parse(data) as Person;")
}

// TestMapsAndRepeatedAcrossLanguages verifies map and repeated field tags and integer-key handling across languages
//
// t: test harness
func TestMapsAndRepeatedAcrossLanguages(t *testing.T) {
	msg := testutil.WithNested(
		testutil.NewMessage("Msg", []*descriptorpb.FieldDescriptorProto{
			testutil.NewStringField("tags", 1, true),
			testutil.NewMessageField("labels", 2, "testpkg.Msg.LabelsEntry", true),
			testutil.NewStringField("name", 3, false),
		}),
		testutil.NewMapEntry("LabelsEntry", testutil.NewIntField("key", 1, false), testutil.NewStringField("value", 2, false)),
	)
	file := testutil.NewFile("test.proto", "testpkg", []*descriptorpb.DescriptorProto{msg})

	assertContains(t, genCode(t, "go", file),
		"Tags []string `json:\"tags,omitempty\" yaml:\"tags,omitempty\"`",
		"Labels map[int32]string `json:\"labels,omitempty\" yaml:\"labels,omitempty\"`",
		"Name string `json:\"name\" yaml:\"name\"`",
	)
	assertContains(t, genCode(t, "c++", file),
		"entries[std::to_string(entry.first)] = entry.second;",
		"static_cast<int32_t>(std::stoll(it.key()))",
	)
	assertContains(t, genCode(t, "python", file),
		"{int(key): value for key, value in",
	)
}

// TestKeywordFieldNamesAreEscaped verifies reserved-word field names are escaped without changing serialized keys
//
// t: test harness
func TestKeywordFieldNamesAreEscaped(t *testing.T) {
	file := testutil.NewFile("test.proto", "testpkg", []*descriptorpb.DescriptorProto{
		testutil.NewMessage("Msg", []*descriptorpb.FieldDescriptorProto{
			testutil.NewStringField("from", 1, false),
			testutil.NewStringField("class", 2, false),
			testutil.NewIntField("operator", 3, false),
		}),
	})
	assertContains(t, genCode(t, "c++", file), "std::string class_;", "int32_t operator_ = 0;", `"class"`, `"operator"`)
	assertContains(t, genCode(t, "python", file), `from_: str = ""`, `class_: str = ""`, `"from"`, `"class"`)
}

// TestCrossFileReferencesAndErrors verifies cross-file imports and error reporting for ungenerated files, missing go_package, or invalid Python module paths
//
// t: test harness
func TestCrossFileReferencesAndErrors(t *testing.T) {
	dep := testutil.NewFile("common/types.proto", "common", []*descriptorpb.DescriptorProto{
		testutil.NewMessage("Address", []*descriptorpb.FieldDescriptorProto{testutil.NewStringField("city", 1, false)}),
	})
	dep.Options = &descriptorpb.FileOptions{GoPackage: proto.String("example.com/gen/common;commonpb")}

	imp := testutil.NewFile("a/msg.proto", "app", []*descriptorpb.DescriptorProto{
		testutil.NewMessage("Msg", []*descriptorpb.FieldDescriptorProto{testutil.NewMessageField("addr", 1, "common.Address", false)}),
	})
	imp.Options = &descriptorpb.FileOptions{GoPackage: proto.String("example.com/gen/a")}

	for _, tt := range []struct {
		lang  string
		wants []string
	}{
		{"go", []string{`commonpb "example.com/gen/common"`, "Addr commonpb.Address"}},
		{"c++", []string{`#include "common/types.h"`, "::common::Address addr;"}},
		{"python", []string{"import common.types as types", "addr: types.Address"}},
		{"typescript", []string{"import * as types from '../common/types';", "addr: types.Address;"}},
	} {
		t.Run(tt.lang, func(t *testing.T) {
			assertContains(t, genCode(t, tt.lang, imp, dep), tt.wants...)
		})
	}

	// ungenerated dependency must error across all languages
	reg := NewTypeRegistry([]*descriptorpb.FileDescriptorProto{dep, imp}, []string{imp.GetName()})
	for _, lang := range []string{"go", "c++", "python", "typescript"} {
		if _, err := newGen(lang, reg).Generate(imp); err == nil || !strings.Contains(err.Error(), "not being generated") {
			t.Errorf("%s: want not-being-generated error, got %v", lang, err)
		}
	}

	// missing go_package on imported file must error in Go
	dep.Options = nil
	regAll := NewTypeRegistry([]*descriptorpb.FileDescriptorProto{dep, imp}, []string{dep.GetName(), imp.GetName()})
	if _, err := NewGoGenerator(regAll).Generate(imp); err == nil || !strings.Contains(err.Error(), "go_package") {
		t.Errorf("go: want go_package error, got %v", err)
	}

	// Python module matching a non-keyword stdlib/method name is valid and aliased cleanly
	jsonDep := testutil.NewFile("common/json.proto", "common", dep.MessageType)
	assertContains(t, genCode(t, "python", imp, jsonDep), "import common.json as json1", "addr: json1.Address")

	// invalid Python module path segment must error in Python
	badDep := testutil.NewFile("my-pkg/types.proto", "common", dep.MessageType)
	regBad := NewTypeRegistry([]*descriptorpb.FileDescriptorProto{badDep, imp}, []string{badDep.GetName(), imp.GetName()})
	if _, err := NewPythonGenerator(regBad).Generate(imp); err == nil || !strings.Contains(err.Error(), "not a valid Python module name") {
		t.Errorf("python: want invalid module path error, got %v", err)
	}
}

// TestTextProtoAndFileHelpersRuntime verifies textproto and file I/O generation across all languages plus Go and Python runtime round-trips
//
// t: test harness
func TestTextProtoAndFileHelpersRuntime(t *testing.T) {
	addr := testutil.NewMessage("Address", []*descriptorpb.FieldDescriptorProto{
		testutil.NewStringField("city", 1, false),
	})
	person := testutil.WithNested(
		testutil.NewMessage("Person", []*descriptorpb.FieldDescriptorProto{
			testutil.NewStringField("name", 1, false),
			testutil.Optional(testutil.NewIntField("age", 2, false)),
			testutil.NewStringField("tags", 3, true),
			testutil.NewMessageField("meta", 4, "testpkg.Person.MetaEntry", true),
			testutil.NewMessageField("home", 5, "testpkg.Address", false),
		}),
		testutil.NewMapEntry("MetaEntry", testutil.NewStringField("key", 1, false), testutil.NewStringField("value", 2, false)),
	)
	file := testutil.NewFile("test.proto", "testpkg", []*descriptorpb.DescriptorProto{addr, person})

	for _, tt := range []struct {
		lang  string
		wants []string
	}{
		{"go", []string{"func (x *Person) ToTextProto()", "func (x *Person) FromTextProto(", "func (x *Person) ToFile(path string)", "func (x *Person) FromFile(path string)", `".txtpb"`}},
		{"c++", []string{"std::string ToTextProto() const", "void FromTextProto(const std::string& data)", "void ToFile(const std::string& path) const", "void FromFile(const std::string& path)", `".txtpb"`}},
		{"python", []string{"def to_textproto(self)", "def from_textproto(cls, data: str)", "def to_file(self, path:", "def from_file(cls, path:", `".txtpb"`}},
		{"typescript", []string{"export type _TpSchema =", "export function toTextProto(obj: Person)", "export function fromTextProto(data: string)", "export function toFile(obj: Person, filePath: string)", "export function fromFile(filePath: string)", `'.txtpb'`}},
	} {
		assertContains(t, genCode(t, tt.lang, file), tt.wants...)
	}

	// runtime round-trip of generated Go code (with local yaml stub so the test works offline)
	dir := t.TempDir()
	yamlDir := filepath.Join(dir, "fakeyaml")
	_ = os.MkdirAll(yamlDir, 0755)
	_ = os.WriteFile(filepath.Join(yamlDir, "go.mod"), []byte("module go.yaml.in/yaml/v4\ngo 1.27\n"), 0644)
	_ = os.WriteFile(filepath.Join(yamlDir, "yaml.go"), []byte("package yaml\nimport \"encoding/json/v2\"\nfunc Marshal(v any) ([]byte, error) { return json.Marshal(v) }\nfunc Unmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module rt\ngo 1.27\nrequire go.yaml.in/yaml/v4 v4.0.0\nreplace go.yaml.in/yaml/v4 => ./fakeyaml\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "test.go"), []byte(genCode(t, "go", file)), 0644)
	goTestSrc := `package testpkg
import ("reflect"; "strings"; "testing")
func TestRT(t *testing.T) {
	age := int32(30)
	p := Person{Name: "Ada", Age: &age, Tags: []string{"a", "b"}, Meta: map[string]string{"k": "v"}, Home: Address{City: "London"}}
	for _, ext := range []string{".json", ".yaml", ".txtpb"} {
		f := "out" + ext
		if err := p.ToFile(f); err != nil { t.Fatal(err) }
		var got Person
		if err := got.FromFile(f); err != nil { t.Fatal(err) }
		if !reflect.DeepEqual(got, p) { t.Fatalf("%s mismatch: %+v != %+v", ext, got, p) }
	}
	if err := p.FromFile("nope.toml"); err == nil || !strings.Contains(err.Error(), "unsupported file extension") || p.Name != "Ada" {
		t.Fatalf("bad ext should error without zeroing receiver: err=%v p=%+v", err, p)
	}
}
`
	_ = os.WriteFile(filepath.Join(dir, "rt_test.go"), []byte(goTestSrc), 0644)
	if out, err := exec.Command("go", "test", "-C", dir, ".").CombinedOutput(); err != nil {
		t.Fatalf("generated Go runtime test failed: %v\n%s", err, out)
	}

	// cross-language runtime round-trip with generated Python (reading Go's out.txtpb too)
	if _, err := exec.LookPath("python3"); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "yaml.py"), []byte("import json\nsafe_dump = json.dumps\nsafe_load = json.loads\n"), 0644)
		_ = os.WriteFile(filepath.Join(dir, "test_mod.py"), []byte(genCode(t, "python", file)), 0644)
		pyScript := `import sys
sys.path.insert(0, sys.argv[1])
import test_mod
p = test_mod.Person.from_file(sys.argv[1] + "/out.txtpb")
assert p == test_mod.Person(name="Ada", age=30, tags=["a", "b"], meta={"k": "v"}, home=test_mod.Address(city="London"))
for ext in (".json", ".yaml", ".txtpb"):
    f = sys.argv[1] + "/py" + ext
    p.to_file(f)
    assert test_mod.Person.from_file(f) == p
`
		if out, err := exec.Command("python3", "-c", pyScript, dir).CombinedOutput(); err != nil {
			t.Fatalf("generated Python runtime test failed: %v\n%s", err, out)
		}
	}
}
