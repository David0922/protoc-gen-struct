package language

import (
	"bytes"
	"fmt"
	"strings"

	"google.golang.org/protobuf/types/descriptorpb"
)

// CppGenerator generates C++ headers with JSON, YAML, textproto, and file I/O helpers
type CppGenerator struct {
	registry   *TypeRegistry
	buf        *bytes.Buffer
	file       *descriptorpb.FileDescriptorProto
	namespaces []string
}

// NewCppGenerator creates a CppGenerator backed by registry
//
// registry: TypeRegistry for resolving message references
//
// gen: configured C++ Generator
func NewCppGenerator(registry *TypeRegistry) Generator {
	return &CppGenerator{registry: registry, buf: &bytes.Buffer{}}
}

// Generate renders a C++ header file for file with include guards, helpers, forward declarations, structs, and converters
//
// side effects:
// - resets g.buf and updates per-file generator state (g.file, g.namespaces)
//
// file: proto file descriptor to generate C++ code for
//
// code: generated C++ header source
//
// error: external file resolution failure
func (g *CppGenerator) Generate(file *descriptorpb.FileDescriptorProto) (string, error) {
	g.buf.Reset()
	g.file = file
	g.namespaces = cppNamespaceSegments(file)

	messages := CollectMessages(file)
	externals, err := ExternalFiles(messages, file, g.registry)
	if err != nil {
		return "", err
	}

	guard := cppIncludeGuard(file.GetName())
	fmt.Fprintf(g.buf, "#ifndef %s\n", guard)
	fmt.Fprintf(g.buf, "#define %s\n", guard)
	fmt.Fprint(g.buf, "\n")

	if len(messages) > 0 {
		g.writeCppIncludes(externals)
		g.buf.WriteString(cppFileHelpers)
		g.writeCppForwardDeclarations(messages)
		g.writeCppYamlBlock(messages, cppYamlDeclTemplate)

		g.openNamespaces()
		for _, msg := range messages {
			g.generateCppMessage(msg)
		}
		g.closeNamespaces()

		g.writeCppYamlBlock(messages, cppYamlDefTemplate)
	}
	fmt.Fprintf(g.buf, "#endif // %s\n", guard)
	return g.buf.String(), nil
}

// openNamespaces writes opening namespace blocks for each segment in g.namespaces
//
// side effects:
// - writes namespace declarations to g.buf
func (g *CppGenerator) openNamespaces() {
	for _, segment := range g.namespaces {
		fmt.Fprintf(g.buf, "namespace %s {\n", segment)
	}
	if len(g.namespaces) > 0 {
		fmt.Fprint(g.buf, "\n")
	}
}

// closeNamespaces writes closing braces for g.namespaces in reverse order
//
// side effects:
// - writes closing namespace braces to g.buf
func (g *CppGenerator) closeNamespaces() {
	for i := len(g.namespaces) - 1; i >= 0; i-- {
		fmt.Fprintf(g.buf, "} // namespace %s\n", g.namespaces[i])
	}
	fmt.Fprint(g.buf, "\n")
}

// writeCppIncludes emits standard library, JSON/YAML, and imported proto header #include directives
//
// side effects:
// - writes #include lines to g.buf
//
// externals: foreign proto files whose generated headers must be included
func (g *CppGenerator) writeCppIncludes(externals []*descriptorpb.FileDescriptorProto) {
	for _, hdr := range []string{"cctype", "cstdint", "fstream", "map", "optional", "sstream", "stdexcept", "string", "string_view", "type_traits", "utility", "vector", "nlohmann/json.hpp", "yaml-cpp/yaml.h"} {
		fmt.Fprintf(g.buf, "#include <%s>\n", hdr)
	}
	if len(externals) > 0 {
		fmt.Fprint(g.buf, "\n")
		for _, ext := range externals {
			fmt.Fprintf(g.buf, "#include %q\n", ProtoFileStem(ext.GetName())+".h")
		}
	}
	fmt.Fprint(g.buf, "\n")
}

// writeCppForwardDeclarations forward-declares every struct so YAML::convert specializations can name them
//
// side effects:
// - writes forward declarations to g.buf
//
// messages: messages being generated
func (g *CppGenerator) writeCppForwardDeclarations(messages []*MessageRef) {
	g.openNamespaces()
	for _, msg := range messages {
		fmt.Fprintf(g.buf, "struct %s;\n", EscapeIdentifier(msg.TypeName, "c++"))
	}
	fmt.Fprint(g.buf, "\n")
	g.closeNamespaces()
}

// writeCppYamlBlock emits a namespace YAML block expanding tmpl for every message
//
// side effects:
// - writes namespace YAML block to g.buf
//
// messages: messages being generated
// tmpl: template string with $Q placeholder for the qualified C++ type name
func (g *CppGenerator) writeCppYamlBlock(messages []*MessageRef, tmpl string) {
	fmt.Fprint(g.buf, "namespace YAML {\n")
	fmt.Fprint(g.buf, "\n")
	for _, msg := range messages {
		g.buf.WriteString(strings.ReplaceAll(tmpl, "$Q", g.qualifiedName(msg)))
	}
	fmt.Fprint(g.buf, "} // namespace YAML\n")
	fmt.Fprint(g.buf, "\n")
}

// generateCppMessage emits one C++ struct with fields, serialization/file methods, and nlohmann converters
//
// side effects:
// - writes struct and converter definitions to g.buf
//
// msg: message reference to emit
func (g *CppGenerator) generateCppMessage(msg *MessageRef) {
	fields := GetMessageFields(msg.Descriptor, g.registry)
	typeName := EscapeIdentifier(msg.TypeName, "c++")
	names := make([]string, len(fields))
	baseTypes := make([]string, len(fields))
	for i, field := range fields {
		names[i] = EscapeIdentifier(field.Name, "c++")
		baseTypes[i] = g.getCppBaseType(field)
	}

	fmt.Fprintf(g.buf, "// %s is a generated struct from proto message %s\n", typeName, msg.FullName)
	fmt.Fprintf(g.buf, "struct %s {\n", typeName)
	for i, field := range fields {
		cppType := baseTypes[i]
		if field.IsOptional {
			cppType = fmt.Sprintf("std::optional<%s>", cppType)
		}
		if init := g.zeroInitializer(field); init != "" {
			fmt.Fprintf(g.buf, "  %s %s = %s;\n", cppType, names[i], init)
		} else {
			fmt.Fprintf(g.buf, "  %s %s;\n", cppType, names[i])
		}
	}
	fmt.Fprint(g.buf, "\n")

	g.writeCppToJSON(fields, names)
	g.writeCppFromJSON(typeName, fields, names, baseTypes)
	g.writeCppToYAML(fields, names)
	g.writeCppFromYAML(typeName, fields, names, baseTypes)
	g.writeCppTextProtoAndFile(typeName, fields, names)
	g.buf.WriteString(strings.ReplaceAll(cppJsonConvertersTemplate, "$T", typeName))
}

// zeroInitializer returns a C++ default member initializer for scalar fields, or empty string for self-defaulting types
//
// field: field metadata
//
// init: initializer expression or empty string
func (g *CppGenerator) zeroInitializer(field *FieldInfo) string {
	if field.IsMap || field.IsRepeated || field.IsOptional ||
		field.Type == descriptorpb.FieldDescriptorProto_TYPE_MESSAGE ||
		field.Type == descriptorpb.FieldDescriptorProto_TYPE_STRING {
		return ""
	}
	return GetZeroValue(field.Type, "c++")
}

// qualifiedName returns the global-namespace-rooted C++ type name for msg (e.g. "::pkg::Msg")
//
// msg: message reference
//
// name: fully qualified C++ type name
func (g *CppGenerator) qualifiedName(msg *MessageRef) string {
	var b strings.Builder
	for _, seg := range cppNamespaceSegments(msg.File) {
		b.WriteString("::" + seg)
	}
	b.WriteString("::" + EscapeIdentifier(msg.TypeName, "c++"))
	return b.String()
}

// cppNamespaceSegments splits a proto file's dotted package into sanitized C++ namespace identifiers
//
// f: proto file descriptor
//
// segments: C++ namespace names, empty if no package is declared
func cppNamespaceSegments(f *descriptorpb.FileDescriptorProto) []string {
	var segments []string
	for _, seg := range strings.Split(f.GetPackage(), ".") {
		if s := SanitizePackageName(seg); s != "" {
			segments = append(segments, s)
		}
	}
	return segments
}

// getCppBaseType returns the C++ type for field ignoring optionality (scalar, message, std::vector, or std::map)
//
// field: field metadata
//
// cppType: C++ type expression
func (g *CppGenerator) getCppBaseType(field *FieldInfo) string {
	if field.IsMap {
		return fmt.Sprintf("std::map<%s, %s>", cppScalarType(field.MapKeyType), g.cppValueType(field.MapValueType, field.MessageType))
	}
	base := g.cppValueType(field.Type, field.MessageType)
	if field.IsRepeated {
		return fmt.Sprintf("std::vector<%s>", base)
	}
	return base
}

// cppValueType resolves a single scalar or message type to its C++ name, qualifying cross-file messages
//
// ft: protobuf field type enum
// messageType: fully qualified proto message name (empty for scalars)
//
// cppType: C++ type name
func (g *CppGenerator) cppValueType(ft descriptorpb.FieldDescriptorProto_Type, messageType string) string {
	if ft != descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
		return cppScalarType(ft)
	}
	ref := g.registry.messages[strings.TrimPrefix(messageType, ".")]
	if ref.File.GetName() == g.file.GetName() {
		return EscapeIdentifier(ref.TypeName, "c++")
	}
	return g.qualifiedName(ref)
}

// cppScalarType maps a supported proto scalar type enum to its C++ type name
//
// ft: protobuf scalar type enum
//
// cppType: C++ scalar type name
func cppScalarType(ft descriptorpb.FieldDescriptorProto_Type) string {
	switch ft {
	case descriptorpb.FieldDescriptorProto_TYPE_BOOL:
		return "bool"
	case descriptorpb.FieldDescriptorProto_TYPE_INT32, descriptorpb.FieldDescriptorProto_TYPE_SINT32, descriptorpb.FieldDescriptorProto_TYPE_SFIXED32:
		return "int32_t"
	case descriptorpb.FieldDescriptorProto_TYPE_INT64, descriptorpb.FieldDescriptorProto_TYPE_SINT64, descriptorpb.FieldDescriptorProto_TYPE_SFIXED64:
		return "int64_t"
	case descriptorpb.FieldDescriptorProto_TYPE_UINT32, descriptorpb.FieldDescriptorProto_TYPE_FIXED32:
		return "uint32_t"
	case descriptorpb.FieldDescriptorProto_TYPE_UINT64, descriptorpb.FieldDescriptorProto_TYPE_FIXED64:
		return "uint64_t"
	case descriptorpb.FieldDescriptorProto_TYPE_FLOAT:
		return "float"
	case descriptorpb.FieldDescriptorProto_TYPE_DOUBLE:
		return "double"
	default:
		return "std::string"
	}
}

// cppKeyFromString builds a C++ expression converting a string JSON key into field's integer map key type
//
// field: map field metadata with an integer key type
// key: C++ expression evaluating to std::string
//
// expr: C++ conversion expression
func cppKeyFromString(field *FieldInfo, key string) string {
	keyType := cppScalarType(field.MapKeyType)
	switch field.MapKeyType {
	case descriptorpb.FieldDescriptorProto_TYPE_UINT32, descriptorpb.FieldDescriptorProto_TYPE_UINT64,
		descriptorpb.FieldDescriptorProto_TYPE_FIXED32, descriptorpb.FieldDescriptorProto_TYPE_FIXED64:
		return fmt.Sprintf("static_cast<%s>(std::stoull(%s))", keyType, key)
	default:
		return fmt.Sprintf("static_cast<%s>(std::stoll(%s))", keyType, key)
	}
}

// writeCppToJSON writes the ToJSON member function serializing fields into a nlohmann::json object
//
// side effects:
// - writes ToJSON method to g.buf
//
// fields: message fields
// names: escaped C++ member names corresponding to fields
func (g *CppGenerator) writeCppToJSON(fields []*FieldInfo, names []string) {
	fmt.Fprint(g.buf, "  nlohmann::json ToJSON() const {\n")
	fmt.Fprint(g.buf, "    nlohmann::json j = nlohmann::json::object();\n")
	for i, field := range fields {
		name := names[i]
		if field.IsMap && field.MapKeyType != descriptorpb.FieldDescriptorProto_TYPE_STRING {
			fmt.Fprint(g.buf, "    {\n")
			fmt.Fprint(g.buf, "      nlohmann::json entries = nlohmann::json::object();\n")
			fmt.Fprintf(g.buf, "      for (const auto& entry : this->%s) {\n", name)
			fmt.Fprint(g.buf, "        entries[std::to_string(entry.first)] = entry.second;\n")
			fmt.Fprint(g.buf, "      }\n")
			fmt.Fprintf(g.buf, "      j[%q] = entries;\n", field.Name)
			fmt.Fprint(g.buf, "    }\n")
		} else if field.IsOptional {
			fmt.Fprintf(g.buf, "    if (this->%s.has_value()) {\n", name)
			fmt.Fprintf(g.buf, "      j[%q] = *this->%s;\n", field.Name, name)
			fmt.Fprint(g.buf, "    }\n")
		} else {
			fmt.Fprintf(g.buf, "    j[%q] = this->%s;\n", field.Name, name)
		}
	}
	fmt.Fprint(g.buf, "    return j;\n")
	fmt.Fprint(g.buf, "  }\n")
	fmt.Fprint(g.buf, "\n")
}

// writeCppFromJSON writes the FromJSON member function resetting *this and decoding all fields from nlohmann::json
//
// side effects:
// - writes FromJSON method to g.buf
//
// typeName: escaped C++ struct name
// fields: message fields
// names: escaped C++ member names corresponding to fields
// baseTypes: resolved C++ base types corresponding to fields
func (g *CppGenerator) writeCppFromJSON(typeName string, fields []*FieldInfo, names, baseTypes []string) {
	fmt.Fprint(g.buf, "  void FromJSON(const nlohmann::json& j) {\n")
	fmt.Fprintf(g.buf, "    *this = %s{};\n", typeName)
	if len(fields) == 0 {
		fmt.Fprint(g.buf, "    (void)j;\n")
	}
	for i, field := range fields {
		fmt.Fprintf(g.buf, "    if (j.contains(%q) && !j[%q].is_null()) {\n", field.Name, field.Name)
		if field.IsMap && field.MapKeyType != descriptorpb.FieldDescriptorProto_TYPE_STRING {
			valType := g.cppValueType(field.MapValueType, field.MessageType)
			fmt.Fprintf(g.buf, "      for (auto it = j[%q].begin(); it != j[%q].end(); ++it) {\n", field.Name, field.Name)
			fmt.Fprintf(g.buf, "        this->%s[%s] = it.value().get<%s>();\n", names[i], cppKeyFromString(field, "it.key()"), valType)
			fmt.Fprint(g.buf, "      }\n")
		} else {
			fmt.Fprintf(g.buf, "      this->%s = j[%q].get<%s>();\n", names[i], field.Name, baseTypes[i])
		}
		fmt.Fprint(g.buf, "    }\n")
	}
	fmt.Fprint(g.buf, "  }\n")
	fmt.Fprint(g.buf, "\n")
}

// writeCppToYAML writes the ToYAML member function serializing fields into a YAML::Node map
//
// side effects:
// - writes ToYAML method to g.buf
//
// fields: message fields
// names: escaped C++ member names corresponding to fields
func (g *CppGenerator) writeCppToYAML(fields []*FieldInfo, names []string) {
	fmt.Fprint(g.buf, "  YAML::Node ToYAML() const {\n")
	fmt.Fprint(g.buf, "    YAML::Node node(YAML::NodeType::Map);\n")
	for i, field := range fields {
		name := names[i]
		if field.IsOptional {
			fmt.Fprintf(g.buf, "    if (this->%s.has_value()) {\n", name)
			fmt.Fprintf(g.buf, "      node[%q] = *this->%s;\n", field.Name, name)
			fmt.Fprint(g.buf, "    }\n")
		} else {
			fmt.Fprintf(g.buf, "    node[%q] = this->%s;\n", field.Name, name)
		}
	}
	fmt.Fprint(g.buf, "    return node;\n")
	fmt.Fprint(g.buf, "  }\n")
	fmt.Fprint(g.buf, "\n")
}

// writeCppFromYAML writes the FromYAML member function resetting *this and decoding all fields from a YAML::Node
//
// side effects:
// - writes FromYAML method to g.buf
//
// typeName: escaped C++ struct name
// fields: message fields
// names: escaped C++ member names corresponding to fields
// baseTypes: resolved C++ base types corresponding to fields
func (g *CppGenerator) writeCppFromYAML(typeName string, fields []*FieldInfo, names, baseTypes []string) {
	fmt.Fprint(g.buf, "  void FromYAML(const YAML::Node& node) {\n")
	fmt.Fprintf(g.buf, "    *this = %s{};\n", typeName)
	if len(fields) == 0 {
		fmt.Fprint(g.buf, "    (void)node;\n")
	}
	for i, field := range fields {
		fmt.Fprintf(g.buf, "    if (node[%q] && !node[%q].IsNull()) {\n", field.Name, field.Name)
		fmt.Fprintf(g.buf, "      this->%s = node[%q].as<%s>();\n", names[i], field.Name, baseTypes[i])
		fmt.Fprint(g.buf, "    }\n")
	}
	fmt.Fprint(g.buf, "  }\n")
	fmt.Fprint(g.buf, "\n")
}

// writeCppTextProtoAndFile writes ToTextProto, FromTextProto, ToFile, and FromFile member functions
//
// side effects:
// - writes textproto and file I/O methods to g.buf
//
// typeName: escaped C++ struct name
// fields: message fields
// names: escaped C++ member names corresponding to fields
func (g *CppGenerator) writeCppTextProtoAndFile(typeName string, fields []*FieldInfo, names []string) {
	fmt.Fprint(g.buf, "  void ToTextProto(std::ostream& out, int ind = 0) const {\n")
	if len(fields) == 0 {
		fmt.Fprint(g.buf, "    (void)out;\n")
		fmt.Fprint(g.buf, "    (void)ind;\n")
	}
	for i, field := range fields {
		fmt.Fprintf(g.buf, "    protoc_gen_struct::tp_write(out, %q, this->%s, ind);\n", field.Name, names[i])
	}
	fmt.Fprint(g.buf, "  }\n")
	fmt.Fprint(g.buf, "\n")

	fmt.Fprint(g.buf, "  void FromTextProto(protoc_gen_struct::TpReader& r) {\n")
	fmt.Fprintf(g.buf, "    *this = %s{};\n", typeName)
	fmt.Fprint(g.buf, "    while (!r.eof() && r.peek() != \"}\") {\n")
	if len(fields) == 0 {
		fmt.Fprint(g.buf, "      r.next();\n")
		fmt.Fprint(g.buf, "      if (r.peek() == \":\") r.next();\n")
		fmt.Fprint(g.buf, "      r.skip_val();\n")
	} else {
		fmt.Fprint(g.buf, "      std::string k = r.next();\n")
		fmt.Fprint(g.buf, "      if (r.peek() == \":\") r.next();\n")
		for i, field := range fields {
			kw := "else if"
			if i == 0 {
				kw = "if"
			}
			fmt.Fprintf(g.buf, "      %s (k == %q) protoc_gen_struct::tp_read(r, this->%s);\n", kw, field.Name, names[i])
		}
		fmt.Fprint(g.buf, "      else r.skip_val();\n")
	}
	fmt.Fprint(g.buf, "    }\n")
	fmt.Fprint(g.buf, "  }\n")
	fmt.Fprint(g.buf, "\n")
	g.buf.WriteString(cppTextProtoTailTemplate)
}

const cppYamlDeclTemplate = `template <>
struct convert<$Q> {
  static Node encode(const $Q& value);
  static bool decode(const Node& node, $Q& value);
};

`

const cppYamlDefTemplate = `inline Node convert<$Q>::encode(const $Q& value) {
  return value.ToYAML();
}

inline bool convert<$Q>::decode(const Node& node, $Q& value) {
  if (!node.IsMap()) {
    return false;
  }
  value.FromYAML(node);
  return true;
}

`

const cppJsonConvertersTemplate = `};

inline void to_json(nlohmann::json& j, const $T& value) {
  j = value.ToJSON();
}

inline void from_json(const nlohmann::json& j, $T& value) {
  value.FromJSON(j);
}

`

const cppTextProtoTailTemplate = `  std::string ToTextProto() const {
    std::ostringstream os;
    ToTextProto(os, 0);
    return os.str();
  }

  void FromTextProto(const std::string& data) {
    protoc_gen_struct::TpReader r(data);
    FromTextProto(r);
    if (!r.eof()) throw std::runtime_error("unexpected trailing token: " + r.peek());
  }

  void ToFile(const std::string& path) const {
    protoc_gen_struct::to_file(path, *this);
  }

  void FromFile(const std::string& path) {
    protoc_gen_struct::from_file(path, *this);
  }

`

const cppFileHelpers = `#ifndef PROTOC_GEN_STRUCT_HELPERS_H_
#define PROTOC_GEN_STRUCT_HELPERS_H_
namespace protoc_gen_struct {

struct TpReader {
  std::vector<std::string> t;
  size_t i = 0;

  explicit TpReader(const std::string& s) {
    for (size_t p = 0; p < s.size();) {
      char c = s[p];
      if (std::isspace(static_cast<unsigned char>(c)) || c == ',' || c == ';') {
        ++p;
      } else if (c == '#') {
        while (p < s.size() && s[p] != '\n') ++p;
      } else if (c == '{' || c == '}' || c == ':') {
        t.emplace_back(1, s[p++]);
      } else if (c == '"') {
        size_t q = p++;
        while (p < s.size() && s[p] != '"') {
          p += (s[p] == '\\' && p + 1 < s.size()) ? 2 : 1;
        }
        if (p < s.size()) ++p;
        t.push_back(s.substr(q, p - q));
      } else {
        size_t q = p;
        while (p < s.size() && !std::isspace(static_cast<unsigned char>(s[p])) &&
               std::string_view("{}:,;#").find(s[p]) == std::string_view::npos) {
          ++p;
        }
        t.push_back(s.substr(q, p - q));
      }
    }
  }

  bool eof() const { return i >= t.size(); }
  std::string peek() const { return i < t.size() ? t[i] : ""; }

  std::string next() {
    if (i >= t.size()) throw std::runtime_error("unexpected EOF in textproto");
    return t[i++];
  }

  void expect(const char* w) {
    std::string g = next();
    if (g != w) throw std::runtime_error("expected " + std::string(w) + ", got " + g);
  }

  void skip_val() {
    if (next() != "{") return;
    for (int d = 1; d > 0;) {
      std::string x = next();
      if (x == "{") ++d;
      else if (x == "}") --d;
    }
  }
};

template <typename T, typename = void>
struct TpCodec {
  static void write(std::ostream& out, const char* name, const T& v, int ind) {
    out << std::string(ind * 2, ' ') << name << " {\n";
    v.ToTextProto(out, ind + 1);
    out << std::string(ind * 2, ' ') << "}\n";
  }
  static void read(TpReader& r, T& v) {
    r.expect("{");
    v.FromTextProto(r);
    r.expect("}");
  }
};

template <typename T>
struct TpCodec<T, std::enable_if_t<std::is_arithmetic_v<T> || std::is_same_v<T, std::string>>> {
  static void write(std::ostream& out, const char* name, const T& v, int ind) {
    out << std::string(ind * 2, ' ') << name << ": " << nlohmann::json(v).dump() << "\n";
  }
  static void read(TpReader& r, T& v) {
    v = nlohmann::json::parse(r.next()).get<T>();
  }
};

template <typename T>
struct TpCodec<std::optional<T>> {
  static void write(std::ostream& out, const char* name, const std::optional<T>& v, int ind) {
    if (v.has_value()) TpCodec<T>::write(out, name, *v, ind);
  }
  static void read(TpReader& r, std::optional<T>& v) {
    T val{};
    TpCodec<T>::read(r, val);
    v = std::move(val);
  }
};

template <typename T>
struct TpCodec<std::vector<T>> {
  static void write(std::ostream& out, const char* name, const std::vector<T>& v, int ind) {
    for (const auto& x : v) TpCodec<T>::write(out, name, x, ind);
  }
  static void read(TpReader& r, std::vector<T>& v) {
    T x{};
    TpCodec<T>::read(r, x);
    v.push_back(std::move(x));
  }
};

template <typename K, typename V>
struct TpCodec<std::map<K, V>> {
  static void write(std::ostream& out, const char* name, const std::map<K, V>& v, int ind) {
    for (const auto& kv : v) {
      out << std::string(ind * 2, ' ') << name << " {\n";
      TpCodec<K>::write(out, "key", kv.first, ind + 1);
      TpCodec<V>::write(out, "value", kv.second, ind + 1);
      out << std::string(ind * 2, ' ') << "}\n";
    }
  }
  static void read(TpReader& r, std::map<K, V>& v) {
    r.expect("{");
    K k{};
    V val{};
    while (!r.eof() && r.peek() != "}") {
      std::string f = r.next();
      if (r.peek() == ":") r.next();
      if (f == "key") TpCodec<K>::read(r, k);
      else if (f == "value") TpCodec<V>::read(r, val);
      else r.skip_val();
    }
    r.expect("}");
    v[std::move(k)] = std::move(val);
  }
};

template <typename T>
inline void tp_write(std::ostream& out, const char* name, const T& v, int ind) {
  TpCodec<T>::write(out, name, v, ind);
}

template <typename T>
inline void tp_read(TpReader& r, T& v) {
  TpCodec<T>::read(r, v);
}

inline std::string file_ext(const std::string& p) {
  auto dot = p.find_last_of('.');
  auto slash = p.find_last_of("/\\");
  if (dot == std::string::npos || (slash != std::string::npos && dot < slash)) return "";
  std::string e = p.substr(dot);
  for (char& c : e) c = static_cast<char>(std::tolower(static_cast<unsigned char>(c)));
  return e;
}

template <typename T>
inline void to_file(const std::string& path, const T& v) {
  std::string ext = file_ext(path);
  std::string data;
  if (ext == ".json") {
    data = v.ToJSON().dump(2) + "\n";
  } else if (ext == ".yaml" || ext == ".yml") {
    std::ostringstream ss;
    ss << v.ToYAML() << '\n';
    data = ss.str();
  } else if (ext == ".txtpb" || ext == ".textproto") {
    data = v.ToTextProto();
  } else {
    throw std::runtime_error("unsupported file extension: " + ext);
  }
  std::ofstream out(path);
  if (!out || !(out << data)) throw std::runtime_error("cannot write file: " + path);
}

template <typename T>
inline void from_file(const std::string& path, T& v) {
  std::string ext = file_ext(path);
  if (ext != ".json" && ext != ".yaml" && ext != ".yml" && ext != ".txtpb" && ext != ".textproto") {
    throw std::runtime_error("unsupported file extension: " + ext);
  }
  std::ifstream in(path);
  if (!in) throw std::runtime_error("cannot open file for reading: " + path);
  std::ostringstream ss;
  ss << in.rdbuf();
  if (ext == ".json") v.FromJSON(nlohmann::json::parse(ss.str()));
  else if (ext == ".yaml" || ext == ".yml") v.FromYAML(YAML::Load(ss.str()));
  else v.FromTextProto(ss.str());
}

} // namespace protoc_gen_struct
#endif // PROTOC_GEN_STRUCT_HELPERS_H_

`

// cppIncludeGuard builds a unique uppercase C++ header include guard macro from a proto file path
//
// name: proto file path
//
// guard: include guard macro name
func cppIncludeGuard(name string) string {
	mangled := strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '_'
	}, strings.ToUpper(ProtoFileStem(name)))
	return fmt.Sprintf("PROTO_%s_%s_H_", mangled, FileHash(name))
}
