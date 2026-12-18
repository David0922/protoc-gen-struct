package language

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strings"

	"google.golang.org/protobuf/types/descriptorpb"
)

var pythonIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// PythonGenerator generates Python dataclasses with JSON, YAML, textproto, and file I/O helpers
type PythonGenerator struct {
	registry *TypeRegistry
	buf      *bytes.Buffer
	file     *descriptorpb.FileDescriptorProto
	aliases  map[string]string
}

// NewPythonGenerator creates a PythonGenerator backed by registry
//
// registry: TypeRegistry for resolving message references
//
// gen: configured Python Generator
func NewPythonGenerator(registry *TypeRegistry) Generator {
	return &PythonGenerator{registry: registry, buf: &bytes.Buffer{}}
}

// Generate renders Python source code for file, including imports, dataclasses, serialization/file methods, and textproto helpers
//
// side effects:
// - resets g.buf and updates per-file generator state (g.file, g.aliases)
//
// file: proto file descriptor to generate Python code for
//
// code: generated Python module source
//
// error: external file resolution or invalid Python module path
func (g *PythonGenerator) Generate(file *descriptorpb.FileDescriptorProto) (string, error) {
	g.buf.Reset()
	g.file = file

	messages := CollectMessages(file)
	if len(messages) == 0 {
		return "", nil
	}

	externals, err := ExternalFiles(messages, file, g.registry)
	if err != nil {
		return "", err
	}

	extra := []string{"Any", "Dict", "List"}
	for _, msg := range messages {
		extra = append(extra, EscapeIdentifier(msg.TypeName, "python"))
	}
	g.aliases = AssignAliases(externals, "python", extra, func(f *descriptorpb.FileDescriptorProto) string {
		return ProtoFileStem(path.Base(f.GetName()))
	})

	if err := g.writePythonImports(externals); err != nil {
		return "", err
	}
	for _, msg := range messages {
		g.generatePythonMessage(msg)
	}
	g.buf.WriteString(pythonFileHelpers)
	return g.buf.String(), nil
}

// writePythonImports writes standard, serialization, typing, and cross-file module imports
//
// side effects:
// - writes import statements to g.buf
//
// externals: foreign proto files whose generated modules must be imported
//
// error: imported proto path contains a segment that is not a valid Python identifier
func (g *PythonGenerator) writePythonImports(externals []*descriptorpb.FileDescriptorProto) error {
	for _, line := range []string{"from __future__ import annotations", "", "from dataclasses import dataclass, field", "import json", "from pathlib import Path as _Path", "import re as _re", "import yaml", "from typing import Any, Dict, List"} {
		fmt.Fprintln(g.buf, line)
	}

	if len(externals) > 0 {
		fmt.Fprint(g.buf, "\n")
		for _, ext := range externals {
			module, err := pythonModulePath(ext.GetName())
			if err != nil {
				return fmt.Errorf("cannot import %s from %s: %w", ext.GetName(), g.file.GetName(), err)
			}
			fmt.Fprintf(g.buf, "import %s as %s\n", module, g.aliases[ext.GetName()])
		}
	}
	fmt.Fprint(g.buf, "\n")
	return nil
}

// pythonModulePath converts a proto file path into a dotted Python module path and validates every segment is a Python identifier
//
// name: proto file path
//
// module: dotted Python module path
//
// error: path segment is not a valid Python identifier or is a Python keyword
func pythonModulePath(name string) (string, error) {
	segments := strings.Split(ProtoFileStem(name), "/")
	for _, seg := range segments {
		if !pythonIdentRe.MatchString(seg) || pythonKeywords[seg] {
			return "", fmt.Errorf("path segment %q is not a valid Python module name", seg)
		}
	}
	return strings.Join(segments, "."), nil
}

// generatePythonMessage emits a Python dataclass and all its dict/JSON/YAML/textproto/file methods for msg
//
// side effects:
// - writes class definition and methods to g.buf
//
// msg: message reference to emit
func (g *PythonGenerator) generatePythonMessage(msg *MessageRef) {
	fields := GetMessageFields(msg.Descriptor, g.registry)
	typeName := EscapeIdentifier(msg.TypeName, "python")
	names := make([]string, len(fields))
	for i, field := range fields {
		names[i] = EscapeIdentifier(field.Name, "python")
	}

	fmt.Fprint(g.buf, "@dataclass\n")
	fmt.Fprintf(g.buf, "class %s:\n", typeName)
	fmt.Fprintf(g.buf, "    \"\"\"generated from proto message %s.\"\"\"\n", msg.FullName)
	fmt.Fprint(g.buf, "\n")

	for i, field := range fields {
		fmt.Fprintf(g.buf, "    %s: %s = %s\n", names[i], g.getPythonType(field), g.getPythonDefault(field))
	}
	fmt.Fprint(g.buf, "\n")

	g.writePythonToDict(fields, names)
	g.writePythonFromDict(typeName, fields, names)
	schema := TextProtoSchema(fields, g.registry, "python", g.aliases)
	strings.NewReplacer("$T", typeName, "$S", schema).WriteString(g.buf, pythonMethodsTemplate)
}

// getPythonType returns the Python type annotation for field (scalar, message, List, Dict, or "| None" for optional)
//
// field: field metadata
//
// pyType: Python type annotation string
func (g *PythonGenerator) getPythonType(field *FieldInfo) string {
	valType := func(ft descriptorpb.FieldDescriptorProto_Type) string {
		if ft != descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
			return pythonScalarType(ft)
		}
		return ResolveMessageName(g.registry, field.MessageType, "python", g.aliases)
	}
	if field.IsMap {
		return fmt.Sprintf("Dict[%s, %s]", pythonScalarType(field.MapKeyType), valType(field.MapValueType))
	}
	base := valType(field.Type)
	if field.IsRepeated {
		return fmt.Sprintf("List[%s]", base)
	}
	if field.IsOptional {
		return base + " | None"
	}
	return base
}

// pythonScalarType maps a supported proto scalar type enum to its Python type name
//
// ft: protobuf scalar type enum
//
// pyType: Python scalar type name
func pythonScalarType(ft descriptorpb.FieldDescriptorProto_Type) string {
	switch ft {
	case descriptorpb.FieldDescriptorProto_TYPE_BOOL:
		return "bool"
	case descriptorpb.FieldDescriptorProto_TYPE_FLOAT, descriptorpb.FieldDescriptorProto_TYPE_DOUBLE:
		return "float"
	case descriptorpb.FieldDescriptorProto_TYPE_STRING:
		return "str"
	default:
		return "int"
	}
}

// getPythonDefault returns the dataclass default or default_factory expression for field
//
// field: field metadata
//
// expr: Python default value expression
func (g *PythonGenerator) getPythonDefault(field *FieldInfo) string {
	switch {
	case field.IsOptional:
		return "None"
	case field.IsMap:
		return "field(default_factory=lambda: {})"
	case field.IsRepeated:
		return "field(default_factory=lambda: [])"
	case field.Type == descriptorpb.FieldDescriptorProto_TYPE_MESSAGE:
		return fmt.Sprintf("field(default_factory=lambda: %s())", ResolveMessageName(g.registry, field.MessageType, "python", g.aliases))
	default:
		return GetZeroValue(field.Type, "python")
	}
}

// writePythonToDict writes the to_dict method converting a dataclass and nested messages into a plain dict
//
// side effects:
// - writes to_dict method to g.buf
//
// fields: message fields
// names: escaped Python attribute names corresponding to fields
func (g *PythonGenerator) writePythonToDict(fields []*FieldInfo, names []string) {
	fmt.Fprint(g.buf, "    def to_dict(self) -> Dict[str, Any]:\n")
	fmt.Fprint(g.buf, "        data: Dict[str, Any] = {}\n")
	for i, field := range fields {
		indent := "        "
		if field.IsOptional {
			fmt.Fprintf(g.buf, "        if self.%s is not None:\n", names[i])
			indent = "            "
		}
		fmt.Fprintf(g.buf, "%sdata[%q] = %s\n", indent, field.Name, g.pythonEncodeExpr(field, names[i]))
	}
	fmt.Fprint(g.buf, "        return data\n")
	fmt.Fprint(g.buf, "\n")
}

// pythonEncodeExpr builds the Python expression encoding attribute name into a JSON/YAML-safe value
//
// field: field metadata
// name: escaped Python attribute name on self
//
// expr: Python expression
func (g *PythonGenerator) pythonEncodeExpr(field *FieldInfo, name string) string {
	self := "self." + name
	if field.IsMap {
		if field.MapValueType != descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
			return fmt.Sprintf("dict(%s)", self)
		}
		return fmt.Sprintf("{key: value.to_dict() for key, value in %s.items()}", self)
	}
	if field.IsRepeated {
		if field.Type != descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
			return fmt.Sprintf("list(%s)", self)
		}
		return fmt.Sprintf("[item.to_dict() for item in %s]", self)
	}
	if field.Type == descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
		return self + ".to_dict()"
	}
	return self
}

// writePythonFromDict writes the from_dict classmethod reconstructing msgName and nested messages from a dict
//
// side effects:
// - writes from_dict method to g.buf
//
// msgName: escaped Python class name
// fields: message fields
// names: escaped Python attribute names corresponding to fields
func (g *PythonGenerator) writePythonFromDict(msgName string, fields []*FieldInfo, names []string) {
	fmt.Fprint(g.buf, "    @classmethod\n")
	fmt.Fprintf(g.buf, "    def from_dict(cls, data: Dict[str, Any] | None) -> '%s':\n", msgName)
	fmt.Fprint(g.buf, "        data = data or {}\n")
	if len(fields) == 0 {
		fmt.Fprint(g.buf, "        return cls()\n")
		fmt.Fprint(g.buf, "\n")
		return
	}
	fmt.Fprint(g.buf, "        return cls(\n")
	for i, field := range fields {
		fmt.Fprintf(g.buf, "            %s=%s,\n", names[i], g.pythonDecodeExpr(field))
	}
	fmt.Fprint(g.buf, "        )\n")
	fmt.Fprint(g.buf, "\n")
}

// pythonDecodeExpr builds the Python expression decoding field from the local data dict in from_dict
//
// field: field metadata
//
// expr: Python decoding expression
func (g *PythonGenerator) pythonDecodeExpr(field *FieldInfo) string {
	key := fmt.Sprintf("data.get(%q)", field.Name)
	msgName := ""
	if field.MessageType != "" {
		msgName = ResolveMessageName(g.registry, field.MessageType, "python", g.aliases)
	}
	if field.IsMap {
		mapKey := "key"
		if field.MapKeyType != descriptorpb.FieldDescriptorProto_TYPE_STRING {
			mapKey = "int(key)"
		}
		if msgName == "" {
			return fmt.Sprintf("{%s: value for key, value in (%s or {}).items()}", mapKey, key)
		}
		return fmt.Sprintf("{%s: %s.from_dict(value) for key, value in (%s or {}).items()}", mapKey, msgName, key)
	}
	if field.IsRepeated {
		if msgName == "" {
			return fmt.Sprintf("list(%s or [])", key)
		}
		return fmt.Sprintf("[%s.from_dict(item) for item in (%s or [])]", msgName, key)
	}
	if msgName != "" {
		if field.IsOptional {
			return fmt.Sprintf("%s.from_dict(%s) if %s is not None else None", msgName, key, key)
		}
		return fmt.Sprintf("%s.from_dict(%s) if %s is not None else %s()", msgName, key, key, msgName)
	}
	if field.IsOptional {
		return key
	}
	return fmt.Sprintf("%s if %s is not None else %s", key, key, GetZeroValue(field.Type, "python"))
}

const pythonMethodsTemplate = `    def to_json(self) -> str:
        return json.dumps(self.to_dict())

    @classmethod
    def from_json(cls, data: str) -> '$T':
        parsed: Dict[str, Any] | None = json.loads(data)
        return cls.from_dict(parsed)

    def to_yaml(self) -> str:
        result: str = yaml.safe_dump(self.to_dict())
        return result

    @classmethod
    def from_yaml(cls, data: str) -> '$T':
        parsed: Dict[str, Any] | None = yaml.safe_load(data)
        return cls.from_dict(parsed)

    @classmethod
    def _tp_schema(cls) -> Dict[str, Any]:
        return {$S}

    def to_textproto(self) -> str:
        return _tp_dump(self.to_dict(), self._tp_schema())

    @classmethod
    def from_textproto(cls, data: str) -> '$T':
        return cls.from_dict(_tp_load(data, cls._tp_schema()))

    def to_file(self, path: str | _Path) -> None:
        _to_file(self, path)

    @classmethod
    def from_file(cls, path: str | _Path) -> '$T':
        return _from_file(cls, path)

`

const pythonFileHelpers = `def _to_file(obj: Any, path: str | _Path) -> None:
    ext = _Path(path).suffix.lower()
    dumpers = {".json": obj.to_json, ".yaml": obj.to_yaml, ".yml": obj.to_yaml, ".txtpb": obj.to_textproto, ".textproto": obj.to_textproto}
    if ext not in dumpers:
        raise ValueError(f"unsupported file extension: {ext}")
    _Path(path).write_text(dumpers[ext](), encoding="utf-8")

def _from_file(cls: Any, path: str | _Path) -> Any:
    ext = _Path(path).suffix.lower()
    loaders = {".json": cls.from_json, ".yaml": cls.from_yaml, ".yml": cls.from_yaml, ".txtpb": cls.from_textproto, ".textproto": cls.from_textproto}
    if ext not in loaders:
        raise ValueError(f"unsupported file extension: {ext}")
    return loaders[ext](_Path(path).read_text(encoding="utf-8"))

def _tp_dump(data: Dict[str, Any], schema: Dict[str, Any], ind: int = 0) -> str:
    pad, out = "  " * ind, []
    for k, kind in schema.items():
        if k not in data or data[k] is None:
            continue
        v = data[k]
        if kind == "s":
            out.append(f"{pad}{k}: {json.dumps(v)}\n")
        elif callable(kind):
            out.append(f"{pad}{k} {{\n{_tp_dump(v, kind(), ind + 1)}{pad}}}\n")
        elif len(kind) == 1:
            elem = kind[0]
            if callable(elem):
                sub = elem()
                out.extend(f"{pad}{k} {{\n{_tp_dump(x, sub, ind + 1)}{pad}}}\n" for x in v)
            else:
                out.extend(f"{pad}{k}: {json.dumps(x)}\n" for x in v)
        else:
            _, vk = kind
            for mk, mv in v.items():
                if callable(vk):
                    vs = f"{pad}  value {{\n{_tp_dump(mv, vk(), ind + 2)}{pad}  }}\n"
                else:
                    vs = f"{pad}  value: {json.dumps(mv)}\n"
                out.append(f"{pad}{k} {{\n{pad}  key: {json.dumps(mk)}\n{vs}{pad}}}\n")
    return "".join(out)

def _tp_load(text: str, schema: Dict[str, Any]) -> Dict[str, Any]:
    toks = [t for t in _re.findall(r'#[^\n]*|"(?:\\.|[^"\\])*"|[{}:]|[^\s{}:,;#]+', text) if not t.startswith("#")]
    pos = 0

    def peek() -> str:
        return toks[pos] if pos < len(toks) else ""

    def nxt() -> str:
        nonlocal pos
        if pos >= len(toks):
            raise ValueError("unexpected EOF in textproto")
        pos += 1
        return toks[pos - 1]

    def expect(w: str) -> None:
        if (g := nxt()) != w:
            raise ValueError(f"expected {w!r}, got {g!r}")

    def skip_val() -> None:
        if nxt() != "{":
            return
        d = 1
        while d > 0:
            x = nxt()
            d += (x == "{") - (x == "}")

    def read_block(sc: Dict[str, Any]) -> Dict[str, Any]:
        expect("{")
        res = read_msg(sc)
        expect("}")
        return res

    def read_entry(kk: str, vk: Any) -> tuple[Any, Any]:
        expect("{")
        mk: Any = "" if kk == "s" else 0
        mv: Any = {} if callable(vk) else None
        while peek() not in ("", "}"):
            f = nxt()
            if peek() == ":":
                nxt()
            if f == "key":
                mk = json.loads(nxt())
            elif f == "value":
                mv = read_block(vk()) if callable(vk) else json.loads(nxt())
            else:
                skip_val()
        expect("}")
        return mk, mv

    def read_msg(sc: Dict[str, Any]) -> Dict[str, Any]:
        res: Dict[str, Any] = {}
        while peek() not in ("", "}"):
            k = nxt()
            if peek() == ":":
                nxt()
            kind = sc.get(k)
            if kind is None:
                skip_val()
            elif kind == "s":
                res[k] = json.loads(nxt())
            elif callable(kind):
                res[k] = read_block(kind())
            elif len(kind) == 1:
                elem = kind[0]
                res.setdefault(k, []).append(read_block(elem()) if callable(elem) else json.loads(nxt()))
            else:
                mk, mv = read_entry(kind[0], kind[1])
                res.setdefault(k, {})[mk] = mv
        return res

    res = read_msg(schema)
    if pos < len(toks):
        raise ValueError(f"unexpected trailing token: {toks[pos]!r}")
    return res
`
