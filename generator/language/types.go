package language

import (
	"fmt"
	"hash/fnv"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/descriptorpb"
)

// Generator emits target-language source code for a single proto file descriptor
type Generator interface {
	Generate(file *descriptorpb.FileDescriptorProto) (string, error)
}

// MessageRef associates a message descriptor with its fully qualified proto name, flattened generated type name, and defining file
type MessageRef struct {
	Descriptor *descriptorpb.DescriptorProto
	FullName   string
	TypeName   string
	File       *descriptorpb.FileDescriptorProto
}

// TypeRegistry indexes all message descriptors across a request and tracks which files are being generated
type TypeRegistry struct {
	messages  map[string]*MessageRef
	generated map[string]bool
}

// NewTypeRegistry builds a TypeRegistry indexing all messages across files and recording which files have generated output
//
// files: all proto file descriptors in the request, including transitive imports
// filesToGenerate: proto file names protoc requested code generation for
//
// registry: populated TypeRegistry
func NewTypeRegistry(files []*descriptorpb.FileDescriptorProto, filesToGenerate []string) *TypeRegistry {
	registry := &TypeRegistry{
		messages:  make(map[string]*MessageRef),
		generated: make(map[string]bool, len(filesToGenerate)),
	}
	for _, name := range filesToGenerate {
		registry.generated[name] = true
	}
	for _, f := range files {
		for _, ref := range assignTypeNames(f) {
			registry.messages[ref.FullName] = ref
		}
	}
	return registry
}

// IsGenerated reports whether name is among the proto files protoc asked to generate code for
//
// name: proto file path
//
// ok: true if code is being generated for name
func (tr *TypeRegistry) IsGenerated(name string) bool {
	return tr.generated[name]
}

// assignTypeNames flattens all messages in f (including nested messages and map entries) into file scope with underscore-joined names
//
// f: proto file descriptor to traverse
//
// refs: all message references in declaration order
func assignTypeNames(f *descriptorpb.FileDescriptorProto) []*MessageRef {
	prefix := ""
	if f.GetPackage() != "" {
		prefix = f.GetPackage() + "."
	}
	var refs []*MessageRef
	var walk func(msg *descriptorpb.DescriptorProto, fullName, typeName string)
	walk = func(msg *descriptorpb.DescriptorProto, fullName, typeName string) {
		refs = append(refs, &MessageRef{Descriptor: msg, FullName: fullName, TypeName: typeName, File: f})
		for _, nested := range msg.NestedType {
			walk(nested, fullName+"."+nested.GetName(), typeName+"_"+nested.GetName())
		}
	}
	for _, msg := range f.MessageType {
		walk(msg, prefix+msg.GetName(), msg.GetName())
	}
	return refs
}

// Resolve looks up a MessageRef by its fully qualified proto name (with or without a leading dot)
//
// typeName: fully qualified proto message name
//
// ref: matching MessageRef
//
// error: message type not found in registry
func (tr *TypeRegistry) Resolve(typeName string) (*MessageRef, error) {
	ref, ok := tr.messages[strings.TrimPrefix(typeName, ".")]
	if !ok {
		return nil, fmt.Errorf("message type not found: %s", typeName)
	}
	return ref, nil
}

// FieldInfo captures normalized metadata for one proto message field used by all language generators
type FieldInfo struct {
	Name         string
	Type         descriptorpb.FieldDescriptorProto_Type
	IsRepeated   bool
	IsOptional   bool
	IsMap        bool
	MapKeyType   descriptorpb.FieldDescriptorProto_Type
	MapValueType descriptorpb.FieldDescriptorProto_Type
	MessageType  string
}

// GetMessageFields extracts normalized FieldInfo entries for all fields of msg, detecting synthetic map entries via registry
//
// msg: message descriptor to inspect
// registry: TypeRegistry for resolving map entries
//
// fields: slice of extracted FieldInfo
func GetMessageFields(msg *descriptorpb.DescriptorProto, registry *TypeRegistry) []*FieldInfo {
	fields := make([]*FieldInfo, len(msg.Field))
	for i, field := range msg.Field {
		info := &FieldInfo{Name: field.GetName()}
		if field.GetLabel() == descriptorpb.FieldDescriptorProto_LABEL_REPEATED &&
			field.GetType() == descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
			if ref, err := registry.Resolve(field.GetTypeName()); err == nil && IsMapEntry(ref.Descriptor) {
				info.IsMap = true
				info.MapKeyType = ref.Descriptor.Field[0].GetType()
				info.MapValueType = ref.Descriptor.Field[1].GetType()
				if info.MapValueType == descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
					info.MessageType = ref.Descriptor.Field[1].GetTypeName()
				}
				fields[i] = info
				continue
			}
		}
		info.IsRepeated = field.GetLabel() == descriptorpb.FieldDescriptorProto_LABEL_REPEATED
		info.IsOptional = field.GetProto3Optional()
		info.Type = field.GetType()
		if info.Type == descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
			info.MessageType = field.GetTypeName()
		}
		fields[i] = info
	}
	return fields
}

// SnakeToTitleCase converts a snake_case identifier to TitleCase while preserving existing casing inside words
//
// s: snake_case input string
//
// title: TitleCase string
func SnakeToTitleCase(s string) string {
	var b strings.Builder
	for _, part := range strings.Split(s, "_") {
		if part != "" {
			b.WriteString(strings.ToUpper(string(part[0])) + part[1:])
		}
	}
	return b.String()
}

// IsMapEntry reports whether msg is a protoc-synthesized map entry message
//
// msg: message descriptor to check
//
// ok: true if msg has the map_entry option set
func IsMapEntry(msg *descriptorpb.DescriptorProto) bool {
	return msg.GetOptions().GetMapEntry()
}

// CollectMessages flattens all non-map-entry messages in file and returns them in topological dependency order
//
// file: proto file descriptor to collect messages from
//
// messages: flattened messages ordered so each follows every same-file message it references
func CollectMessages(file *descriptorpb.FileDescriptorProto) []*MessageRef {
	byName := make(map[string]*MessageRef)
	var declared []*MessageRef
	for _, ref := range assignTypeNames(file) {
		byName[ref.FullName] = ref
		if !IsMapEntry(ref.Descriptor) {
			declared = append(declared, ref)
		}
	}
	return sortMessagesByDependency(declared, byName)
}

// sortMessagesByDependency topologically sorts declared messages so each message appears after its local dependencies
//
// declared: non-map-entry messages in declaration order
// byName: lookup map of all messages in the file (including map entries) keyed by full proto name
//
// sorted: messages in dependency order
func sortMessagesByDependency(declared []*MessageRef, byName map[string]*MessageRef) []*MessageRef {
	visited := make(map[string]bool, len(byName))
	result := make([]*MessageRef, 0, len(declared))
	var visit func(ref *MessageRef)
	visit = func(ref *MessageRef) {
		if visited[ref.FullName] {
			return
		}
		visited[ref.FullName] = true
		for _, dep := range localDependencies(ref.Descriptor, byName) {
			visit(dep)
		}
		result = append(result, ref)
	}
	for _, ref := range declared {
		visit(ref)
	}
	return result
}

// localDependencies returns same-file non-map-entry messages referenced by msg's fields or map values
//
// msg: message descriptor whose fields to scan
// byName: lookup map of all messages in the file (including map entries) keyed by full proto name
//
// deps: referenced same-file messages
func localDependencies(msg *descriptorpb.DescriptorProto, byName map[string]*MessageRef) []*MessageRef {
	var deps []*MessageRef
	for _, field := range msg.Field {
		if field.GetType() != descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
			continue
		}
		ref, ok := byName[strings.TrimPrefix(field.GetTypeName(), ".")]
		if !ok {
			continue
		}
		if !IsMapEntry(ref.Descriptor) {
			deps = append(deps, ref)
		} else if len(ref.Descriptor.Field) >= 2 && ref.Descriptor.Field[1].GetType() == descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
			if valRef, ok := byName[strings.TrimPrefix(ref.Descriptor.Field[1].GetTypeName(), ".")]; ok && !IsMapEntry(valRef.Descriptor) {
				deps = append(deps, valRef)
			}
		}
	}
	return deps
}

// SanitizePackageName converts the last dotted segment of pkg into a valid ASCII identifier
//
// pkg: proto package or identifier string
//
// ident: sanitized identifier, or empty string if pkg is empty
func SanitizePackageName(pkg string) string {
	if pkg == "" {
		return ""
	}
	parts := strings.Split(pkg, ".")
	var b strings.Builder
	for i, c := range parts[len(parts)-1] {
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if isLetter || c == '_' || (c >= '0' && c <= '9' && i > 0) {
			b.WriteRune(c)
		} else {
			b.WriteRune('_')
		}
	}
	return b.String()
}

const pythonKeywordsStr = "False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield"

var pythonKeywords = setOf(pythonKeywordsStr)

var reservedWords = map[string]map[string]bool{
	"go":         setOf("break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var bytes filepath fmt json os reflect regexp strings yaml ToJSON FromJSON ToYAML FromYAML ToTextProto FromTextProto ToFile FromFile"),
	"c++":        setOf("alignas alignof and asm auto bool break case catch char class const constexpr continue decltype default delete do double dynamic_cast else enum explicit export extern false float for friend goto if inline int long mutable namespace new noexcept not nullptr operator or private protected public register reinterpret_cast requires return short signed sizeof static static_assert static_cast struct switch template this thread_local throw true try typedef typeid typename union unsigned using virtual void volatile wchar_t while xor ToJSON FromJSON ToYAML FromYAML ToTextProto FromTextProto ToFile FromFile"),
	"python":     setOf(pythonKeywordsStr + " field json yaml dataclass annotations to_dict from_dict to_json from_json to_yaml from_yaml to_textproto from_textproto to_file from_file"),
	"typescript": setOf("yaml break case catch class const continue debugger default delete do else enum export extends false finally for function if import in instanceof new null return super switch this throw true try typeof var void while with implements interface let package private protected public static yield any boolean never number object string symbol undefined unknown"),
}

// setOf constructs a boolean membership map from whitespace-separated words
//
// list: whitespace-separated reserved words
//
// set: lookup map containing every word
func setOf(list string) map[string]bool {
	words := strings.Fields(list)
	set := make(map[string]bool, len(words))
	for _, w := range words {
		set[w] = true
	}
	return set
}

// EscapeIdentifier appends underscores to name until it does not collide with a reserved word in language
//
// name: candidate identifier
// language: target language key (go, c++, python, typescript)
//
// safe: escaped identifier
func EscapeIdentifier(name, language string) string {
	for reservedWords[language][name] {
		name += "_"
	}
	return name
}

// ExternalFiles returns sorted foreign proto files whose types are referenced by messages
//
// messages: messages being generated in current
// current: proto file currently being generated
// registry: TypeRegistry for resolving references and checking generation status
//
// files: referenced foreign proto files sorted by file name
//
// error: unresolved type or reference into a file not being generated
func ExternalFiles(messages []*MessageRef, current *descriptorpb.FileDescriptorProto, registry *TypeRegistry) ([]*descriptorpb.FileDescriptorProto, error) {
	seen := make(map[string]*descriptorpb.FileDescriptorProto)
	for _, msg := range messages {
		for _, field := range GetMessageFields(msg.Descriptor, registry) {
			if field.MessageType == "" {
				continue
			}
			ref, err := registry.Resolve(field.MessageType)
			if err != nil {
				return nil, fmt.Errorf("field %s: %w", field.Name, err)
			}
			if ref.File.GetName() == current.GetName() {
				continue
			}
			if !registry.IsGenerated(ref.File.GetName()) {
				return nil, fmt.Errorf("field %s refers to %s in %s, which is not being generated", field.Name, strings.TrimPrefix(field.MessageType, "."), ref.File.GetName())
			}
			seen[ref.File.GetName()] = ref.File
		}
	}

	files := make([]*descriptorpb.FileDescriptorProto, 0, len(seen))
	for _, f := range seen {
		files = append(files, f)
	}
	slices.SortFunc(files, func(a, b *descriptorpb.FileDescriptorProto) int {
		return strings.Compare(a.GetName(), b.GetName())
	})
	return files, nil
}

// AssignAliases assigns each imported file a unique alias avoiding language reserved words, extraReserved, and earlier aliases
//
// files: imported proto files in stable order
// lang: target language key for reserved-word lookup
// extraReserved: additional identifiers (such as local type names) that aliases must avoid
// base: function producing the preferred alias for a file
//
// aliases: map from proto file name to assigned import alias
func AssignAliases(files []*descriptorpb.FileDescriptorProto, lang string, extraReserved []string, base func(*descriptorpb.FileDescriptorProto) string) map[string]string {
	aliases := make(map[string]string, len(files))
	taken := make(map[string]bool, len(reservedWords[lang])+len(extraReserved)+len(files))
	for name := range reservedWords[lang] {
		taken[name] = true
	}
	for _, name := range extraReserved {
		taken[name] = true
	}
	for _, f := range files {
		preferred := SanitizePackageName(base(f))
		if preferred == "" {
			preferred = "pb"
		}
		alias := preferred
		for i := 1; taken[alias]; i++ {
			alias = fmt.Sprintf("%s%d", preferred, i)
		}
		taken[alias] = true
		aliases[f.GetName()] = alias
	}
	return aliases
}

// ProtoFileStem strips the extension from a proto file path while keeping its directory prefix
//
// name: proto file path
//
// stem: path without its file extension
func ProtoFileStem(name string) string { return strings.TrimSuffix(name, path.Ext(name)) }

// FileHash returns an 8-character uppercase FNV-32a hex hash of name for unique per-file symbols and include guards
//
// name: proto file path
//
// hash: 8-digit uppercase hexadecimal hash
func FileHash(name string) string {
	sum := fnv.New32a()
	sum.Write([]byte(name))
	return fmt.Sprintf("%08X", sum.Sum32())
}

// ResolveMessageName resolves a validated proto message type name to its local or alias-qualified identifier in lang
//
// registry: TypeRegistry for resolving message references
// messageType: fully qualified proto message name
// lang: target language key for escaping
// aliases: map from imported proto file name to import alias
//
// name: local or alias-qualified message name
func ResolveMessageName(registry *TypeRegistry, messageType, lang string, aliases map[string]string) string {
	ref := registry.messages[strings.TrimPrefix(messageType, ".")]
	name := EscapeIdentifier(ref.TypeName, lang)
	if alias := aliases[ref.File.GetName()]; alias != "" {
		return alias + "." + name
	}
	return name
}

// TextProtoSchema builds the comma-separated textproto schema entries for fields shared by Python and TypeScript:
// "s" or Msg._tp_schema for singular, [val] for repeated, and ["s"|"n", val] for maps
//
// fields: message fields to encode
// registry: TypeRegistry for resolving message references
// lang: target language key ("python" or "typescript")
// aliases: map from imported proto file name to import alias
//
// entries: comma-separated `"name": expr` schema entries
func TextProtoSchema(fields []*FieldInfo, registry *TypeRegistry, lang string, aliases map[string]string) string {
	entries := make([]string, len(fields))
	for i, field := range fields {
		val := `"s"`
		if field.MessageType != "" {
			val = ResolveMessageName(registry, field.MessageType, lang, aliases) + "._tp_schema"
		}
		expr := val
		if field.IsMap {
			kk := "n"
			if field.MapKeyType == descriptorpb.FieldDescriptorProto_TYPE_STRING {
				kk = "s"
			}
			expr = fmt.Sprintf("[%q, %s]", kk, val)
		} else if field.IsRepeated {
			expr = "[" + val + "]"
		}
		entries[i] = fmt.Sprintf("%q: %s", field.Name, expr)
	}
	return strings.Join(entries, ", ")
}

// RelativeImportPath computes a ./ or ../ prefixed module path from fromFile's directory to toStem
//
// fromFile: proto file path of the importing file
// toStem: extensionless proto path of the imported file
//
// relPath: relative slash-separated import path
func RelativeImportPath(fromFile, toStem string) string {
	rel, _ := filepath.Rel(path.Dir(fromFile), toStem)
	rel = filepath.ToSlash(rel)
	if !strings.HasPrefix(rel, ".") {
		return "./" + rel
	}
	return rel
}

// GetZeroValue returns the target-language zero value literal for a proto scalar type
//
// ft: protobuf field type enum
// language: target language key (go, c++, python, typescript)
//
// literal: source-code zero value expression
func GetZeroValue(ft descriptorpb.FieldDescriptorProto_Type, language string) string {
	switch ft {
	case descriptorpb.FieldDescriptorProto_TYPE_BOOL:
		if language == "python" {
			return "False"
		}
		return "false"
	case descriptorpb.FieldDescriptorProto_TYPE_STRING:
		return `""`
	case descriptorpb.FieldDescriptorProto_TYPE_FLOAT:
		if language == "c++" {
			return "0.0f"
		}
		return "0.0"
	case descriptorpb.FieldDescriptorProto_TYPE_DOUBLE:
		return "0.0"
	default:
		return "0"
	}
}
