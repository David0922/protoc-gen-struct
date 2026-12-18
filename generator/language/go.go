package language

import (
	"bytes"
	"fmt"
	"path"
	"strings"

	"google.golang.org/protobuf/types/descriptorpb"
)

// GoGenerator generates Go structs with JSON, YAML, textproto, and file I/O helpers
type GoGenerator struct {
	registry *TypeRegistry
	buf      *bytes.Buffer
	file     *descriptorpb.FileDescriptorProto
	aliases  map[string]string
}

// NewGoGenerator creates a GoGenerator backed by registry
//
// registry: TypeRegistry for resolving message references
//
// gen: configured Go Generator
func NewGoGenerator(registry *TypeRegistry) Generator {
	return &GoGenerator{registry: registry, buf: &bytes.Buffer{}}
}

// Generate renders Go source code for file, including imports, structs, serialization/file methods, and textproto helpers
//
// side effects:
// - resets g.buf and updates per-file generator state (g.file, g.aliases)
//
// file: proto file descriptor to generate Go code for
//
// code: generated Go source code
//
// error: import resolution failure
func (g *GoGenerator) Generate(file *descriptorpb.FileDescriptorProto) (string, error) {
	g.buf.Reset()
	g.file = file

	messages := CollectMessages(file)
	externals, err := g.resolveImports(messages)
	if err != nil {
		return "", err
	}

	pkg := goPackageName(file)
	if pkg == "" {
		pkg = "main"
	}
	fmt.Fprintf(g.buf, "package %s\n", pkg)
	fmt.Fprint(g.buf, "\n")
	if len(messages) == 0 {
		return g.buf.String(), nil
	}

	g.writeGoImports(externals)
	for _, msg := range messages {
		g.generateGoMessage(msg)
	}
	g.buf.WriteString(strings.ReplaceAll(goFileHelpers, "$H", FileHash(file.GetName())))
	return g.buf.String(), nil
}

// resolveImports finds external proto files referenced by messages, skips same-package files, and assigns unique import aliases
//
// side effects:
// - sets g.aliases
//
// messages: messages being generated in g.file
//
// imports: foreign proto files requiring Go import declarations
//
// error: unresolved/ungenerated external reference or missing go_package option on an imported file
func (g *GoGenerator) resolveImports(messages []*MessageRef) ([]*descriptorpb.FileDescriptorProto, error) {
	externals, err := ExternalFiles(messages, g.file, g.registry)
	if err != nil {
		return nil, err
	}

	currentPath, _ := goPackageOption(g.file)
	imports := make([]*descriptorpb.FileDescriptorProto, 0, len(externals))
	for _, ext := range externals {
		importPath, _ := goPackageOption(ext)
		if importPath == "" {
			return nil, fmt.Errorf("cannot generate Go for %s: %s declares no go_package option", g.file.GetName(), ext.GetName())
		}
		if currentPath != "" && importPath == currentPath {
			continue
		}
		imports = append(imports, ext)
	}

	localNames := make([]string, len(messages))
	for i, msg := range messages {
		localNames[i] = EscapeIdentifier(msg.TypeName, "go")
	}
	g.aliases = AssignAliases(imports, "go", localNames, goPackageName)
	return imports, nil
}

// writeGoImports writes the Go import block
//
// side effects:
// - writes import statements to g.buf
//
// externals: foreign proto files to import
func (g *GoGenerator) writeGoImports(externals []*descriptorpb.FileDescriptorProto) {
	fmt.Fprint(g.buf, "import (\n")
	for _, pkg := range []string{"bytes", "encoding/json/v2", "fmt", "os", "path/filepath", "reflect", "regexp", "strings"} {
		fmt.Fprintf(g.buf, "\t%q\n", pkg)
	}
	fmt.Fprint(g.buf, "\n")
	fmt.Fprint(g.buf, "\t\"go.yaml.in/yaml/v4\"\n")
	if len(externals) > 0 {
		fmt.Fprint(g.buf, "\n")
		for _, ext := range externals {
			importPath, _ := goPackageOption(ext)
			fmt.Fprintf(g.buf, "\t%s %q\n", g.aliases[ext.GetName()], importPath)
		}
	}
	fmt.Fprint(g.buf, ")\n")
	fmt.Fprint(g.buf, "\n")
}

// generateGoMessage emits a Go struct definition and its serialization/file methods for msg
//
// side effects:
// - writes struct and method definitions to g.buf
//
// msg: message reference to emit
func (g *GoGenerator) generateGoMessage(msg *MessageRef) {
	typeName := EscapeIdentifier(msg.TypeName, "go")
	fmt.Fprintf(g.buf, "// %s is a generated struct from proto message %s\n", typeName, msg.FullName)
	fmt.Fprintf(g.buf, "type %s struct {\n", typeName)
	for _, field := range GetMessageFields(msg.Descriptor, g.registry) {
		fmt.Fprintf(g.buf, "\t%s %s `%s`\n", EscapeIdentifier(SnakeToTitleCase(field.Name), "go"), g.getGoType(field), g.getGoTag(field))
	}
	fmt.Fprint(g.buf, "}\n")
	fmt.Fprint(g.buf, "\n")

	strings.NewReplacer("$T", typeName, "$H", FileHash(g.file.GetName())).WriteString(g.buf, goMethodsTemplate)
}

const goMethodsTemplate = `func (x *$T) ToJSON() ([]byte, error) {
	return json.Marshal(x)
}

func (x *$T) FromJSON(data []byte) error {
	*x = $T{}
	return json.Unmarshal(data, x)
}

func (x *$T) ToYAML() ([]byte, error) {
	return yaml.Marshal(x)
}

func (x *$T) FromYAML(data []byte) error {
	*x = $T{}
	return yaml.Unmarshal(data, x)
}

func (x *$T) ToTextProto() ([]byte, error) {
	return _tp_$H{}.marshal(x)
}

func (x *$T) FromTextProto(data []byte) error {
	*x = $T{}
	return _tp_$H{}.unmarshal(data, x)
}

func (x *$T) ToFile(path string) error {
	return _tp_$H{}.writeFile(path, x)
}

func (x *$T) FromFile(path string) error {
	return _tp_$H{}.readFile(path, x)
}

`

// getGoTag builds the json/yaml struct tags for field (omitzero for optional JSON, omitempty for optional YAML and collections)
//
// field: field metadata
//
// tag: struct tag contents without surrounding backticks
func (g *GoGenerator) getGoTag(field *FieldInfo) string {
	if field.IsOptional {
		return fmt.Sprintf(`json:"%s,omitzero" yaml:"%s,omitempty"`, field.Name, field.Name)
	}
	if field.IsRepeated || field.IsMap {
		return fmt.Sprintf(`json:"%s,omitempty" yaml:"%s,omitempty"`, field.Name, field.Name)
	}
	return fmt.Sprintf(`json:"%s" yaml:"%s"`, field.Name, field.Name)
}

// getGoType returns the Go type for field, handling maps, slices, messages, and optional pointers
//
// field: field metadata
//
// goType: Go type expression
func (g *GoGenerator) getGoType(field *FieldInfo) string {
	if field.IsMap {
		return fmt.Sprintf("map[%s]%s", goScalarType(field.MapKeyType), g.goValueType(field.MapValueType, field.MessageType))
	}
	base := g.goValueType(field.Type, field.MessageType)
	if field.IsRepeated {
		return "[]" + base
	}
	if field.IsOptional {
		return "*" + base
	}
	return base
}

// goValueType resolves a single scalar or message type to its Go spelling, qualifying foreign packages by alias
//
// ft: protobuf field type enum
// messageType: fully qualified proto message name (empty for scalars)
//
// goType: Go type name
func (g *GoGenerator) goValueType(ft descriptorpb.FieldDescriptorProto_Type, messageType string) string {
	if ft != descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
		return goScalarType(ft)
	}
	return ResolveMessageName(g.registry, messageType, "go", g.aliases)
}

// goScalarType maps a supported proto scalar type enum to its Go type name
//
// ft: protobuf scalar type enum
//
// goType: Go scalar type name
func goScalarType(ft descriptorpb.FieldDescriptorProto_Type) string {
	switch ft {
	case descriptorpb.FieldDescriptorProto_TYPE_BOOL:
		return "bool"
	case descriptorpb.FieldDescriptorProto_TYPE_INT32, descriptorpb.FieldDescriptorProto_TYPE_SINT32, descriptorpb.FieldDescriptorProto_TYPE_SFIXED32:
		return "int32"
	case descriptorpb.FieldDescriptorProto_TYPE_INT64, descriptorpb.FieldDescriptorProto_TYPE_SINT64, descriptorpb.FieldDescriptorProto_TYPE_SFIXED64:
		return "int64"
	case descriptorpb.FieldDescriptorProto_TYPE_UINT32, descriptorpb.FieldDescriptorProto_TYPE_FIXED32:
		return "uint32"
	case descriptorpb.FieldDescriptorProto_TYPE_UINT64, descriptorpb.FieldDescriptorProto_TYPE_FIXED64:
		return "uint64"
	case descriptorpb.FieldDescriptorProto_TYPE_FLOAT:
		return "float32"
	case descriptorpb.FieldDescriptorProto_TYPE_DOUBLE:
		return "float64"
	default:
		return "string"
	}
}

// goPackageOption splits a proto file's go_package option into its import path and Go package name
//
// f: proto file descriptor
//
// importPath: Go module import path, or empty string if unset
// pkgName: Go package name, or empty string if unset
func goPackageOption(f *descriptorpb.FileDescriptorProto) (string, string) {
	option := f.GetOptions().GetGoPackage()
	if option == "" {
		return "", ""
	}
	if importPath, name, found := strings.Cut(option, ";"); found {
		return importPath, name
	}
	return option, path.Base(option)
}

// goPackageName determines the sanitized Go package identifier for f from go_package or the proto package
//
// f: proto file descriptor
//
// pkgName: sanitized Go package name, or empty string if neither option nor package is set
func goPackageName(f *descriptorpb.FileDescriptorProto) string {
	if _, name := goPackageOption(f); name != "" {
		return SanitizePackageName(name)
	}
	return SanitizePackageName(f.GetPackage())
}

const goFileHelpers = `var _tpRe_$H = regexp.MustCompile("#[^\\n]*|\"(?:\\\\.|[^\"\\\\])*\"|[{}:]|[^\\s{}:,;#]+")

type _tp_$H struct{}

func (h _tp_$H) marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	h.writeMsg(&b, reflect.ValueOf(v).Elem(), 0)
	return b.Bytes(), nil
}

func (h _tp_$H) writeMsg(b *bytes.Buffer, v reflect.Value, ind int) {
	for i, t := 0, v.Type(); i < v.NumField(); i++ {
		if name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ","); name != "" {
			h.writeField(b, name, v.Field(i), ind)
		}
	}
}

func (h _tp_$H) writeField(b *bytes.Buffer, name string, v reflect.Value, ind int) {
	pad := strings.Repeat("  ", ind)
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			h.writeField(b, name, v.Elem(), ind)
		}
	case reflect.Slice:
		for i := range v.Len() {
			h.writeField(b, name, v.Index(i), ind)
		}
	case reflect.Map:
		for iter := v.MapRange(); iter.Next(); {
			fmt.Fprintf(b, "%s%s {\n", pad, name)
			h.writeField(b, "key", iter.Key(), ind+1)
			h.writeField(b, "value", iter.Value(), ind+1)
			fmt.Fprintf(b, "%s}\n", pad)
		}
	case reflect.Struct:
		fmt.Fprintf(b, "%s%s {\n", pad, name)
		h.writeMsg(b, v, ind+1)
		fmt.Fprintf(b, "%s}\n", pad)
	default:
		raw, _ := json.Marshal(v.Interface())
		fmt.Fprintf(b, "%s%s: %s\n", pad, name, raw)
	}
}

type _tpR_$H struct {
	t []string
	i int
}

func (r *_tpR_$H) peek() string {
	if r.i < len(r.t) {
		return r.t[r.i]
	}
	return ""
}

func (r *_tpR_$H) next() (string, error) {
	if r.i >= len(r.t) {
		return "", fmt.Errorf("unexpected EOF in textproto")
	}
	s := r.t[r.i]
	r.i++
	return s, nil
}

func (r *_tpR_$H) expect(want string) error {
	if got, err := r.next(); err != nil || got != want {
		return fmt.Errorf("expected %q, got %q", want, got)
	}
	return nil
}

func (r *_tpR_$H) skipVal() error {
	tok, err := r.next()
	if err != nil || tok != "{" {
		return err
	}
	for d := 1; d > 0; {
		t, err := r.next()
		if err != nil {
			return err
		}
		if t == "{" {
			d++
		} else if t == "}" {
			d--
		}
	}
	return nil
}

func (r *_tpR_$H) readMsg(v reflect.Value) error {
	fields := make(map[string]int, v.NumField())
	for i, t := 0, v.Type(); i < v.NumField(); i++ {
		if name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ","); name != "" {
			fields[name] = i
		}
	}
	for r.i < len(r.t) && r.peek() != "}" {
		k, _ := r.next()
		if r.peek() == ":" {
			r.i++
		}
		if idx, ok := fields[k]; ok {
			if err := r.readField(v.Field(idx)); err != nil {
				return err
			}
		} else if err := r.skipVal(); err != nil {
			return err
		}
	}
	return nil
}

func (r *_tpR_$H) readField(v reflect.Value) error {
	switch v.Kind() {
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		if err := r.readField(p.Elem()); err != nil {
			return err
		}
		v.Set(p)
	case reflect.Slice:
		e := reflect.New(v.Type().Elem()).Elem()
		if err := r.readField(e); err != nil {
			return err
		}
		v.Set(reflect.Append(v, e))
	case reflect.Map:
		if v.IsNil() {
			v.Set(reflect.MakeMap(v.Type()))
		}
		if err := r.expect("{"); err != nil {
			return err
		}
		mk, mv := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		for r.i < len(r.t) && r.peek() != "}" {
			k, _ := r.next()
			if r.peek() == ":" {
				r.i++
			}
			switch k {
			case "key":
				if err := r.readField(mk); err != nil {
					return err
				}
			case "value":
				if err := r.readField(mv); err != nil {
					return err
				}
			default:
				if err := r.skipVal(); err != nil {
					return err
				}
			}
		}
		if err := r.expect("}"); err != nil {
			return err
		}
		v.SetMapIndex(mk, mv)
	case reflect.Struct:
		if err := r.expect("{"); err != nil {
			return err
		}
		if err := r.readMsg(v); err != nil {
			return err
		}
		return r.expect("}")
	default:
		tok, err := r.next()
		if err != nil {
			return err
		}
		return json.Unmarshal([]byte(tok), v.Addr().Interface())
	}
	return nil
}

func (_tp_$H) unmarshal(data []byte, v any) error {
	var toks []string
	for _, t := range _tpRe_$H.FindAllString(string(data), -1) {
		if t[0] != '#' {
			toks = append(toks, t)
		}
	}
	r := &_tpR_$H{t: toks}
	if err := r.readMsg(reflect.ValueOf(v).Elem()); err != nil {
		return err
	}
	if r.i < len(r.t) {
		return fmt.Errorf("unexpected trailing token %q", r.t[r.i])
	}
	return nil
}

func (_tp_$H) writeFile(path string, v interface{ ToJSON() ([]byte, error); ToYAML() ([]byte, error); ToTextProto() ([]byte, error) }) error {
	fn := map[string]func() ([]byte, error){".json": v.ToJSON, ".yaml": v.ToYAML, ".yml": v.ToYAML, ".txtpb": v.ToTextProto, ".textproto": v.ToTextProto}[strings.ToLower(filepath.Ext(path))]
	if fn == nil {
		return fmt.Errorf("unsupported file extension: %s", filepath.Ext(path))
	}
	data, err := fn()
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

func (_tp_$H) readFile(path string, v interface{ FromJSON([]byte) error; FromYAML([]byte) error; FromTextProto([]byte) error }) error {
	fn := map[string]func([]byte) error{".json": v.FromJSON, ".yaml": v.FromYAML, ".yml": v.FromYAML, ".txtpb": v.FromTextProto, ".textproto": v.FromTextProto}[strings.ToLower(filepath.Ext(path))]
	if fn == nil {
		return fmt.Errorf("unsupported file extension: %s", filepath.Ext(path))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return fn(data)
}
`
