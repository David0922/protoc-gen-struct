package language

import (
	"bytes"
	"fmt"
	"path"
	"strings"

	"google.golang.org/protobuf/types/descriptorpb"
)

// TypescriptGenerator generates TypeScript interfaces with JSON, YAML, textproto, and file I/O helpers
type TypescriptGenerator struct {
	registry *TypeRegistry
	buf      *bytes.Buffer
	file     *descriptorpb.FileDescriptorProto
	aliases  map[string]string
}

// NewTypescriptGenerator creates a TypescriptGenerator backed by registry
//
// registry: TypeRegistry for resolving message references
//
// gen: configured TypeScript Generator
func NewTypescriptGenerator(registry *TypeRegistry) Generator {
	return &TypescriptGenerator{registry: registry, buf: &bytes.Buffer{}}
}

// Generate renders TypeScript source code for file, including imports, interfaces, namespaces, and textproto/file helpers
//
// side effects:
// - resets g.buf and updates per-file generator state (g.file, g.aliases)
//
// file: proto file descriptor to generate TypeScript code for
//
// code: generated TypeScript module source
//
// error: external file resolution failure
func (g *TypescriptGenerator) Generate(file *descriptorpb.FileDescriptorProto) (string, error) {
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

	localNames := make([]string, len(messages))
	for i, msg := range messages {
		localNames[i] = EscapeIdentifier(msg.TypeName, "typescript")
	}
	g.aliases = AssignAliases(externals, "typescript", localNames, func(f *descriptorpb.FileDescriptorProto) string {
		return ProtoFileStem(path.Base(f.GetName()))
	})

	g.writeTypescriptImports(externals)
	for _, msg := range messages {
		g.generateTypescriptMessage(msg)
	}
	g.buf.WriteString(typescriptFileHelpers)
	return g.buf.String(), nil
}

// writeTypescriptImports writes fs, path, yaml, and relative cross-file module imports
//
// side effects:
// - writes import statements to g.buf
//
// externals: foreign proto files whose generated modules must be imported
func (g *TypescriptGenerator) writeTypescriptImports(externals []*descriptorpb.FileDescriptorProto) {
	fmt.Fprint(g.buf, "import * as _fs from 'fs';\n")
	fmt.Fprint(g.buf, "import * as _path from 'path';\n")
	fmt.Fprint(g.buf, "import * as yaml from 'yaml';\n")
	if len(externals) > 0 {
		fmt.Fprint(g.buf, "\n")
		for _, ext := range externals {
			rel := RelativeImportPath(g.file.GetName(), ProtoFileStem(ext.GetName()))
			fmt.Fprintf(g.buf, "import * as %s from '%s';\n", g.aliases[ext.GetName()], rel)
		}
	}
	fmt.Fprint(g.buf, "\n")
}

// generateTypescriptMessage emits an exported interface and companion namespace with serialization/file helpers for msg
//
// side effects:
// - writes interface and namespace definitions to g.buf
//
// msg: message reference to emit
func (g *TypescriptGenerator) generateTypescriptMessage(msg *MessageRef) {
	fields := GetMessageFields(msg.Descriptor, g.registry)
	typeName := EscapeIdentifier(msg.TypeName, "typescript")
	fmt.Fprintf(g.buf, "// %s is a generated interface from proto message %s\n", typeName, msg.FullName)
	fmt.Fprintf(g.buf, "export interface %s {\n", typeName)
	for _, field := range fields {
		opt := ""
		if field.IsOptional {
			opt = "?"
		}
		fmt.Fprintf(g.buf, "  %s%s: %s;\n", field.Name, opt, g.getTypescriptType(field))
	}
	fmt.Fprint(g.buf, "}\n")
	fmt.Fprint(g.buf, "\n")

	fmt.Fprintf(g.buf, "export namespace %s {\n", typeName)
	g.writeTypescriptFromObject(typeName, fields)
	schema := TextProtoSchema(fields, g.registry, "typescript", g.aliases)
	strings.NewReplacer("$T", typeName, "$S", schema).WriteString(g.buf, tsMethodsTemplate)
	fmt.Fprint(g.buf, "}\n")
	fmt.Fprint(g.buf, "\n")
}

// writeTypescriptFromObject writes the fromObject helper rebuilding msgName with defaults and optional-property checks
//
// side effects:
// - writes fromObject function to g.buf
//
// msgName: escaped TypeScript interface name
// fields: message fields
func (g *TypescriptGenerator) writeTypescriptFromObject(msgName string, fields []*FieldInfo) {
	fmt.Fprintf(g.buf, "  export function fromObject(data: unknown): %s {\n", msgName)
	fmt.Fprint(g.buf, "    const source = (data ?? {}) as Record<string, unknown>;\n")
	fmt.Fprintf(g.buf, "    const result: %s = {\n", msgName)
	for _, field := range fields {
		if field.IsOptional {
			continue
		}
		fmt.Fprintf(g.buf, "      %s: %s,\n", field.Name, g.typescriptDecodeExpr(field))
	}
	fmt.Fprint(g.buf, "    };\n")

	for _, field := range fields {
		if !field.IsOptional {
			continue
		}
		tsType := g.getTypescriptType(field)
		fmt.Fprintf(g.buf, "    if (source[%q] !== undefined && source[%q] !== null) {\n", field.Name, field.Name)
		if field.Type == descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
			fmt.Fprintf(g.buf, "      result.%s = %s.fromObject(source[%q]);\n", field.Name, tsType, field.Name)
		} else {
			fmt.Fprintf(g.buf, "      result.%s = source[%q] as %s;\n", field.Name, field.Name, tsType)
		}
		fmt.Fprint(g.buf, "    }\n")
	}
	fmt.Fprint(g.buf, "    return result;\n")
	fmt.Fprint(g.buf, "  }\n")
	fmt.Fprint(g.buf, "\n")
}

// typescriptDecodeExpr builds the TypeScript expression decoding a non-optional field from source in fromObject
//
// field: non-optional field metadata
//
// expr: TypeScript decoding expression
func (g *TypescriptGenerator) typescriptDecodeExpr(field *FieldInfo) string {
	key := fmt.Sprintf("source[%q]", field.Name)
	msgName := ""
	if field.MessageType != "" {
		msgName = ResolveMessageName(g.registry, field.MessageType, "typescript", g.aliases)
	}
	if field.IsMap {
		mapType := g.getTypescriptType(field)
		if msgName == "" {
			return fmt.Sprintf("{ ...((%s ?? {}) as %s) }", key, mapType)
		}
		return fmt.Sprintf("Object.fromEntries(Object.entries((%s ?? {}) as Record<string, unknown>).map(([key, value]) => [key, %s.fromObject(value)])) as %s", key, msgName, mapType)
	}
	if field.IsRepeated {
		if msgName == "" {
			return fmt.Sprintf("((%s ?? []) as %s[])", key, tsScalarType(field.Type))
		}
		return fmt.Sprintf("((%s ?? []) as unknown[]).map((item) => %s.fromObject(item))", key, msgName)
	}
	if msgName != "" {
		return fmt.Sprintf("%s.fromObject(%s)", msgName, key)
	}
	return fmt.Sprintf("((%s ?? %s) as %s)", key, GetZeroValue(field.Type, "typescript"), tsScalarType(field.Type))
}

// getTypescriptType returns the TypeScript type expression for field (scalar, message, array, or Record)
//
// field: field metadata
//
// tsType: TypeScript type expression
func (g *TypescriptGenerator) getTypescriptType(field *FieldInfo) string {
	valType := func(ft descriptorpb.FieldDescriptorProto_Type) string {
		if ft != descriptorpb.FieldDescriptorProto_TYPE_MESSAGE {
			return tsScalarType(ft)
		}
		return ResolveMessageName(g.registry, field.MessageType, "typescript", g.aliases)
	}
	if field.IsMap {
		return fmt.Sprintf("Record<%s, %s>", tsScalarType(field.MapKeyType), valType(field.MapValueType))
	}
	base := valType(field.Type)
	if field.IsRepeated {
		return base + "[]"
	}
	return base
}

// tsScalarType maps a supported proto scalar type enum to its TypeScript type name
//
// ft: protobuf scalar type enum
//
// tsType: TypeScript scalar type name
func tsScalarType(ft descriptorpb.FieldDescriptorProto_Type) string {
	switch ft {
	case descriptorpb.FieldDescriptorProto_TYPE_BOOL:
		return "boolean"
	case descriptorpb.FieldDescriptorProto_TYPE_STRING:
		return "string"
	default:
		return "number"
	}
}

const tsMethodsTemplate = `  export function toJSON(obj: $T): string {
    return JSON.stringify(obj);
  }

  export function fromJSON(data: string): $T {
    return fromObject(JSON.parse(data));
  }

  export function toYAML(obj: $T): string {
    return yaml.stringify(obj);
  }

  export function fromYAML(data: string): $T {
    return fromObject(yaml.parse(data));
  }

  export function _tp_schema(): _TpSchema {
    return { $S };
  }

  export function toTextProto(obj: $T): string {
    return _tpDump(obj, _tp_schema());
  }

  export function fromTextProto(data: string): $T {
    return fromObject(_tpLoad(data, _tp_schema()));
  }

  export function toFile(obj: $T, filePath: string): void {
    _toFile(obj, filePath, toJSON, toYAML, toTextProto);
  }

  export function fromFile(filePath: string): $T {
    return _fromFile(filePath, fromJSON, fromYAML, fromTextProto);
  }

`

const typescriptFileHelpers = `export type _TpSchema = Record<string, 's' | (() => _TpSchema) | ['s' | (() => _TpSchema)] | ['s' | 'n', 's' | (() => _TpSchema)]>;

function _toFile<T>(obj: T, filePath: string, toJ: (v: T) => string, toY: (v: T) => string, toT: (v: T) => string): void {
  const ext = _path.extname(filePath).toLowerCase();
  const fn = ext === '.json' ? toJ : (ext === '.yaml' || ext === '.yml') ? toY : (ext === '.txtpb' || ext === '.textproto') ? toT : null;
  if (!fn) throw new Error('unsupported file extension: ' + ext);
  _fs.writeFileSync(filePath, fn(obj), 'utf8');
}

function _fromFile<T>(filePath: string, fromJ: (s: string) => T, fromY: (s: string) => T, fromT: (s: string) => T): T {
  const ext = _path.extname(filePath).toLowerCase();
  const fn = ext === '.json' ? fromJ : (ext === '.yaml' || ext === '.yml') ? fromY : (ext === '.txtpb' || ext === '.textproto') ? fromT : null;
  if (!fn) throw new Error('unsupported file extension: ' + ext);
  return fn(_fs.readFileSync(filePath, 'utf8'));
}

function _tpDump(obj: unknown, schema: _TpSchema, ind = 0): string {
  const src = (obj ?? {}) as Record<string, unknown>;
  const pad = '  '.repeat(ind);
  let out = '';
  for (const [k, kind] of Object.entries(schema)) {
    const v = src[k];
    if (v === undefined || v === null) continue;
    if (kind === 's') {
      out += pad + k + ': ' + JSON.stringify(v) + '\n';
    } else if (typeof kind === 'function') {
      out += pad + k + ' {\n' + _tpDump(v, kind(), ind + 1) + pad + '}\n';
    } else if (kind.length === 1) {
      const elem = kind[0];
      if (typeof elem === 'function') {
        const sub = elem();
        for (const x of v as unknown[]) out += pad + k + ' {\n' + _tpDump(x, sub, ind + 1) + pad + '}\n';
      } else {
        for (const x of v as unknown[]) out += pad + k + ': ' + JSON.stringify(x) + '\n';
      }
    } else {
      const [kk, vk] = kind;
      for (const [mk, mv] of Object.entries(v as Record<string, unknown>)) {
        const ks = kk === 's' ? JSON.stringify(mk) : mk;
        const vs = typeof vk === 'function'
          ? pad + '  value {\n' + _tpDump(mv, vk(), ind + 2) + pad + '  }\n'
          : pad + '  value: ' + JSON.stringify(mv) + '\n';
        out += pad + k + ' {\n' + pad + '  key: ' + ks + '\n' + vs + pad + '}\n';
      }
    }
  }
  return out;
}

function _tpLoad(text: string, schema: _TpSchema): Record<string, unknown> {
  const toks = (text.match(/#[^\n]*|"(?:\\.|[^"\\])*"|[{}:]|[^\s{}:,;#]+/g) ?? []).filter((t) => t[0] !== '#');
  let i = 0;
  const peek = (): string => (i < toks.length ? toks[i] : '');
  const next = (): string => {
    if (i >= toks.length) throw new Error('unexpected EOF in textproto');
    return toks[i++];
  };
  const expect = (w: string): void => {
    const g = next();
    if (g !== w) throw new Error('expected ' + w + ', got ' + g);
  };
  const skipVal = (): void => {
    if (next() !== '{') return;
    for (let d = 1; d > 0;) {
      const x = next();
      if (x === '{') d++;
      else if (x === '}') d--;
    }
  };
  const readBlock = (sc: _TpSchema): Record<string, unknown> => {
    expect('{');
    const r = readMsg(sc);
    expect('}');
    return r;
  };
  const readEntry = (kk: 's' | 'n', vk: 's' | (() => _TpSchema)): [string, unknown] => {
    expect('{');
    let mk = kk === 's' ? '' : '0';
    let mv: unknown = typeof vk === 'function' ? {} : undefined;
    while (peek() && peek() !== '}') {
      const f = next();
      if (peek() === ':') next();
      if (f === 'key') mk = String(JSON.parse(next()));
      else if (f === 'value') mv = typeof vk === 'function' ? readBlock(vk()) : JSON.parse(next());
      else skipVal();
    }
    expect('}');
    return [mk, mv];
  };
  const readMsg = (sc: _TpSchema): Record<string, unknown> => {
    const res: Record<string, unknown> = {};
    while (peek() && peek() !== '}') {
      const k = next();
      if (peek() === ':') next();
      const kind = Object.prototype.hasOwnProperty.call(sc, k) ? sc[k] : undefined;
      if (!kind) {
        skipVal();
      } else if (kind === 's') {
        res[k] = JSON.parse(next());
      } else if (typeof kind === 'function') {
        res[k] = readBlock(kind());
      } else if (kind.length === 1) {
        const elem = kind[0];
        ((res[k] ??= []) as unknown[]).push(typeof elem === 'function' ? readBlock(elem()) : JSON.parse(next()));
      } else {
        const [mk, mv] = readEntry(kind[0], kind[1]);
        ((res[k] ??= {}) as Record<string, unknown>)[mk] = mv;
      }
    }
    return res;
  };
  const res = readMsg(schema);
  if (i < toks.length) throw new Error('unexpected trailing token: ' + toks[i]);
  return res;
}
`
