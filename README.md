# protoc-gen-struct

a minimal protoc plugin that generates struct definitions and serialization helpers for multiple languages (C++, Go, Python, TypeScript)

## features

- **minimal code generation**: generates only essential struct/class/interface definitions
- **multi-language support**: C++, Go, Python, TypeScript
- **serialization helpers**: JSON, YAML, and textproto (`.txtpb`) serialization/deserialization and file read/write (`ToFile`/`FromFile`) functions
- **interoperable output**: all four languages serialize under the proto field name, so output
  written by one is readable by the others
- **optional fields**: proto3 `optional` maps to each language's idiomatic presence type
- **cross-file imports**: a type from an imported proto is imported and qualified, not renamed
- **type validation**: rejects unsupported types and circular dependencies

## supported types

- primitives: `bool`, all integer types (`int32`, `int64`, `uint32`, `uint64`, `sint32`, `sint64`, `fixed32`, `fixed64`, `sfixed32`, `sfixed64`)
- floating point: `float`, `double`
- string: `string`
- collections: `repeated` (lists), `map`
- messages: nested message types, and messages from imported proto files
- presence: proto3 `optional` on singular fields (see [field kinds](#field-kinds))

## field kinds

a **singular** field is one that holds at most one value: any field that is neither `repeated`
nor a `map`. the word describes how many values the field holds, not what type they are — a
singular field can be a scalar (`string`, `bool`, any integer or float type) or a message

singular fields come in two forms, and the rest of this document always says which one it means:

- a **plain singular** field is declared with no label at all: `string name = 1;`. it has no
  "unset" state. it always holds a value, which is the zero value (`""`, `0`, `false`, or a
  message whose own fields are all zero) until something else is assigned
- an **optional singular** field is declared with the `optional` keyword:
  `optional string nickname = 2;`. it tracks presence, so "unset" is distinguishable from "set to
  the zero value"

"singular" on its own covers both forms. `optional` is only legal on a singular field — proto3
rejects it on `repeated` fields and maps — so "optional field" and "optional singular field"
always mean the same thing

that gives four kinds of field. the kind is decided by how the field is declared, never by its
type:

| kind                  | declared with | holds                          | example                           |
| --------------------- | ------------- | ------------------------------ | --------------------------------- |
| **plain singular**    | no label      | exactly one value              | `string name = 1;`                |
| **optional singular** | `optional`    | one value, or nothing          | `optional string nickname = 2;`   |
| **repeated**          | `repeated`    | zero or more values            | `repeated string tags = 3;`       |
| **map**               | `map<K, V>`   | zero or more key/value entries | `map<string, string> labels = 4;` |

one difference from standard protobuf: there, a message-typed field always tracks presence, with
or without `optional`. here a plain singular message is held by value like any other plain
singular field, so it has no "unset" state either — declare it `optional` to get one

## output layout

one output file is produced per input proto, keeping the source directory: `a/b/msg.proto`
becomes `a/b/msg.go`

messages are emitted in dependency order rather than declaration order, so a message always
follows every message it holds by value. nested messages are flattened into file scope under a
qualified name — `User.Inner` becomes `User_Inner` — so two messages that each nest an `Inner`
stay distinct

## optional fields

an [optional singular](#field-kinds) field — one declared `optional` in proto3 — is generated so
that "unset" is distinguishable from "set to the zero value":

| language   | declaration                                               | behaviour                                 |
| ---------- | --------------------------------------------------------- | ----------------------------------------- |
| C++        | `std::optional<T> x;`                                     | unset fields are skipped when serializing |
| Go         | `X *T`, tagged `json:",omitzero"` and `yaml:",omitempty"` | a nil pointer is omitted from the output  |
| Python     | `x: T \| None = None`                                     | `None` represents an unset field          |
| TypeScript | `x?: T`                                                   | the property may be left off entirely     |

```proto
message Person {
  string first_name = 1;
  optional string middle_name = 2;
}
```

```go
type Person struct {
	FirstName string `json:"first_name" yaml:"first_name"`
	MiddleName *string `json:"middle_name,omitzero" yaml:"middle_name,omitempty"`
}
```

```cpp
struct Person {
  std::string first_name;
  std::optional<std::string> middle_name;
};
```

```python
@dataclass
class Person:
    first_name: str = ""
    middle_name: str | None = None
```

```typescript
export interface Person {
  first_name: string;
  middle_name?: string;
}
```

Go uses a pointer rather than a bare omit option because an omit option alone cannot express
presence: it treats a field explicitly set to its zero value exactly like an unset one. which
omit option each kind of field gets is listed under
[Go struct tags](#go-struct-tags-omitzero-and-omitempty)

the generated Go code imports `encoding/json/v2`, so it requires Go 1.27 or later

`optional` applies to singular fields only — proto3 does not allow it on `repeated` fields or
maps, which already represent absence as "empty"

## Go struct tags: `omitzero` and `omitempty`

only the Go generator emits omit options; the other three decide what to leave out in the
serializer code they generate (see [the comparison below](#what-each-language-leaves-out)). the
option a Go field gets depends on its [kind](#field-kinds) — plain singular, optional singular,
repeated or map — and never on its element type, so a scalar and a message are always tagged
alike. the example declarations are the fields of the `Person` message below:

| field kind                           | example declaration               | Go type             | `json` tag  | `yaml` tag  | left out of the output when           |
| ------------------------------------ | --------------------------------- | ------------------- | ----------- | ----------- | ------------------------------------- |
| plain singular scalar                | `string name = 1;`                | `string`            | _(none)_    | _(none)_    | never; the zero value is written      |
| plain singular message               | `Address home = 3;`               | `Address`           | _(none)_    | _(none)_    | never; written even when all-zero     |
| optional singular scalar             | `optional string nickname = 4;`   | `*string`           | `omitzero`  | `omitempty` | the pointer is `nil`                  |
| optional singular message            | `optional Address work = 5;`      | `*Address`          | `omitzero`  | `omitempty` | the pointer is `nil`                  |
| repeated, scalar or message elements | `repeated string tags = 6;`       | `[]string`          | `omitempty` | `omitempty` | the slice is `nil` or has no elements |
| map, scalar or message values        | `map<string, string> labels = 7;` | `map[string]string` | `omitempty` | `omitempty` | the map is `nil` or has no entries    |

read the other way round:

- **`omitzero`** appears in exactly one place: the `json` key of an optional singular field
- **`omitempty`** appears on the `yaml` key of every optional singular field, and on both the
  `json` and `yaml` keys of every repeated field and map
- **neither** is used on a plain singular field. it is always written, zero value or not
- no key ever carries both options

```proto
message Address { string city = 1; }

message Person {
  string name = 1;
  int32 age = 2;
  Address home = 3;
  optional string nickname = 4;
  optional Address work = 5;
  repeated string tags = 6;
  map<string, string> labels = 7;
}
```

```go
type Person struct {
	Name string `json:"name" yaml:"name"`
	Age int32 `json:"age" yaml:"age"`
	Home Address `json:"home" yaml:"home"`
	Nickname *string `json:"nickname,omitzero" yaml:"nickname,omitempty"`
	Work *Address `json:"work,omitzero" yaml:"work,omitempty"`
	Tags []string `json:"tags,omitempty" yaml:"tags,omitempty"`
	Labels map[string]string `json:"labels,omitempty" yaml:"labels,omitempty"`
}
```

```go
(&Person{}).ToJSON()
// {"name":"","age":0,"home":{"city":""}}
// the plain singular fields are written at their zero value; everything else is left out:
// the optional singular fields because they are nil, the slice and map because they are empty

nick := ""
(&Person{Nickname: &nick, Work: &Address{}, Tags: []string{}, Labels: map[string]string{}}).ToJSON()
// {"name":"","age":0,"home":{"city":""},"nickname":"","work":{"city":""}}
// an optional singular field set to a zero value is written; an empty slice or map is still
// left out

(&Person{Tags: []string{""}, Labels: map[string]string{"k": ""}}).ToJSON()
// {"name":"","age":0,"home":{"city":""},"tags":[""],"labels":{"k":""}}
// a slice or map is judged by its length, not by what its elements hold
```

`ToYAML` leaves out exactly the same fields in each case

why the options differ:

- **optional singular, `json` key: `omitzero`, not `omitempty`.** `encoding/json/v2` defines
  `omitempty` by the _encoded_ value — it drops anything that encodes as `null`, `""`, `{}` or
  `[]`. that would drop a pointer to `""`, or to a message that encodes as `{}`, and lose the
  presence the pointer exists to carry. `omitzero` looks at the Go value instead, and the only
  zero pointer is `nil`
- **optional singular, `yaml` key: `omitempty`.** the YAML library's `omitempty` already treats
  a non-nil pointer as non-empty, so it drops only `nil`
- **repeated and map, both keys: `omitempty`, not `omitzero`.** proto3 gives these fields no
  presence — empty and absent mean the same thing — and canonical protobuf JSON leaves an empty
  one out. `omitzero` would drop only a `nil` slice or map and still write an empty non-nil one
  (`[]string{}`) as `[]`; `omitempty` drops both
- **plain singular: no option.** nothing is omitted here, so every such field the message
  declares appears in the document, whatever its value

### what each language leaves out

`omitzero` and `omitempty` are Go struct tag options, so they appear nowhere in the C++, Python
or TypeScript output. the equivalent behaviour there is written into the generated serializers:

| language   | plain singular at its zero value | optional singular, unset           | optional singular, set to its zero value | empty repeated / map   |
| ---------- | -------------------------------- | ---------------------------------- | ---------------------------------------- | ---------------------- |
| Go         | written                          | omitted (`omitzero` / `omitempty`) | written                                  | omitted (`omitempty`)  |
| C++        | written                          | omitted (`has_value()` check)      | written                                  | written as `[]` / `{}` |
| Python     | written                          | omitted (`is not None` check)      | written                                  | written as `[]` / `{}` |
| TypeScript | written                          | omitted (the property is absent)   | written                                  | written as `[]` / `{}` |

all four agree on singular fields: a plain singular field is always written, and an optional
singular field is written exactly when it is set, whatever value it is set to. empty collections
are the one place they differ, and only on the writing side: every generator reads a missing
collection and an empty one as the same thing

## serialized field names

all four generators serialize under the proto field name (`first_name`), so JSON or YAML written
by one can be read by the others. the Go struct tags, the C++ and Python member names, and the
TypeScript interface properties all use it directly

a proto field whose name is a reserved word in the target language — `from` and `class` are both
legal proto field names — is renamed in the generated code by appending an underscore
(`class_`). only the member is renamed; the serialized key stays the proto field name, so this
never affects the wire format

reading is lenient in every language: a field the writer left out takes its zero value, an
explicit `null` is treated as absent, and an empty list or map is interchangeable with a missing
one. that is what makes output from any one generator loadable by the other three, since they do
not all make the same choice about emitting empty values

integer map keys are written as strings in JSON (as JSON requires) and converted back to integers
when read, so `map<int64, T>` round-trips as the declared type rather than degrading to strings.
TypeScript is the exception the language forces: a JavaScript object key is always a string, so
the generated type is `Record<number, T>` and indexing by a number works, but `Object.keys` still
hands back strings

## unsupported types

each of these is refused with an error rather than generated incorrectly:

- `enum` — use integers instead
- `bytes` — not supported
- `oneof` — would need a tagged union to be represented faithfully
- `map` with a `bool` key — Go's `encoding/json/v2` cannot encode one, so it could never round-trip
- circular message references
- any syntax other than `proto3`

RPC service definitions are ignored; only messages produce output

well-known types (`google.protobuf.Timestamp`, `Duration`, `Struct`, and the rest) are not
special-cased. they live in protos this plugin is not generating, so a field using one is refused
by the rule below — use an `int64` unix timestamp or a string instead

## referring to other proto files

a type from an imported proto is imported and qualified rather than renamed, but that only works
when the imported file is being generated too — the import points at _this plugin's_ output for
it. pass every proto in the dependency closure to the same `protoc` invocation:

```bash
protoc --struct_out=. --struct_opt=go a/msg.proto common/types.proto
```

referring to a type from a file that is not being generated is an error naming the file, rather
than an import of a module that does not exist

## installation

```bash
go install ./...
```

or build manually:

```bash
go build -o protoc-gen-struct
```

then make the binary available to protoc (e.g., add to `$PATH`)

## usage

```bash
protoc --go_out=. --go_opt=paths=source_relative \
       --struct_out=. --struct_opt=go \
       example.proto
```

for other languages, replace `--struct_opt=go` with:

- `--struct_opt=c++` for C++
- `--struct_opt=python` for Python
- `--struct_opt=typescript` for TypeScript

## project structure

```
.
├── main.go                          # plugin entry point
├── generator/
│   ├── generator.go                 # high-level code generation
│   └── language/
│       ├── types.go                 # type definitions and helpers
│       ├── go.go                    # Go code generator
│       ├── cpp.go                   # C++ code generator
│       ├── python.go                # Python code generator
│       └── typescript.go            # TypeScript code generator
├── validator/
│   └── validator.go                 # type validation and circular dependency detection
├── testutil/
│   └── testutil.go                  # test helpers
└── README.md
```

## generated code examples

### Go

```go
package testpkg

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

type Person struct {
	FirstName string `json:"first_name" yaml:"first_name"`
	Age int32 `json:"age" yaml:"age"`
}

func (x *Person) ToJSON() ([]byte, error) {
	return json.Marshal(x)
}

func (x *Person) FromJSON(data []byte) error {
	*x = Person{}
	return json.Unmarshal(data, x)
}

// ... (ToYAML, FromYAML, ToTextProto, FromTextProto, ToFile, FromFile follow)
```

### C++

```cpp
#ifndef PROTO_TEST_C1C986BD_H_
#define PROTO_TEST_C1C986BD_H_

#include <cctype>
#include <cstdint>
#include <fstream>
#include <map>
#include <optional>
#include <sstream>
#include <stdexcept>
#include <string>
#include <string_view>
#include <type_traits>
#include <utility>
#include <vector>
#include <nlohmann/json.hpp>
#include <yaml-cpp/yaml.h>

// ... (protoc_gen_struct textproto and file I/O helpers)

namespace testpkg {

struct Person;

} // namespace testpkg

namespace YAML {

template <>
struct convert<::testpkg::Person> {
  static Node encode(const ::testpkg::Person& value);
  static bool decode(const Node& node, ::testpkg::Person& value);
};

} // namespace YAML

namespace testpkg {

struct Person {
  std::string first_name;
  int32_t age = 0;

  nlohmann::json ToJSON() const {
    // ...
  }

  void FromJSON(const nlohmann::json& j) {
    *this = Person{};
    // ...
  }

  // ... (ToYAML, FromYAML, ToTextProto, FromTextProto, ToFile, FromFile follow)
};

inline void to_json(nlohmann::json& j, const Person& value) {
  j = value.ToJSON();
}

// ... (from_json, and the YAML::convert definitions, follow)

} // namespace testpkg
#endif // PROTO_TEST_C1C986BD_H_
```

the `to_json`/`from_json` overloads and the `YAML::convert` specialization are what let a struct
be nested inside another: both libraries look those up by name when serializing a member, and
neither can see the member functions on its own

### Python

```python
from __future__ import annotations

from dataclasses import dataclass, field
import json
from pathlib import Path as _Path
import re as _re
import yaml
from typing import Any, Dict, List

@dataclass
class Person:
    first_name: str = ""
    age: int = 0

    def to_dict(self) -> Dict[str, Any]:
        data: Dict[str, Any] = {}
        data["first_name"] = self.first_name
        data["age"] = self.age
        return data

    @classmethod
    def from_dict(cls, data: Dict[str, Any] | None) -> 'Person':
        data = data or {}
        return cls(
            first_name=data.get("first_name") if data.get("first_name") is not None else "",
            age=data.get("age") if data.get("age") is not None else 0,
        )

    def to_json(self) -> str:
        return json.dumps(self.to_dict())

    @classmethod
    def from_json(cls, data: str) -> 'Person':
        parsed: Dict[str, Any] | None = json.loads(data)
        return cls.from_dict(parsed)

    # ... (to_yaml, from_yaml, to_textproto, from_textproto, to_file, from_file follow)
```

serialization goes through `to_dict`/`from_dict` rather than `__dict__`: `json.dumps` cannot
encode a nested dataclass, and `yaml.dump` would write a `!!python/object:` tag that the
generated `from_yaml` refuses to read back

### TypeScript

```typescript
import * as _fs from 'fs';
import * as _path from 'path';
import * as yaml from 'yaml';

export interface Person {
  first_name: string;
  age: number;
}

export namespace Person {
  export function fromObject(data: unknown): Person {
    const source = (data ?? {}) as Record<string, unknown>;
    const result: Person = {
      first_name: ((source["first_name"] ?? "") as string),
      age: ((source["age"] ?? 0) as number),
    };
    return result;
  }

  export function toJSON(obj: Person): string {
    return JSON.stringify(obj);
  }

  export function fromJSON(data: string): Person {
    return fromObject(JSON.parse(data));
  }

  // ... (toYAML, fromYAML, toTextProto, fromTextProto, toFile, fromFile follow)
}
```

both decoders go through `fromObject` rather than casting the parsed document: a cast asserts
every property is present without making it so, which left `fromJSON("{}")` returning an object
whose fields were all `undefined`. rebuilding property by property gives the same zero values the
other three generators produce

## types from another proto file

a message defined in an imported proto is generated into that file's own output, so referring to
it emits an import:

| language   | import                                     | reference           |
| ---------- | ------------------------------------------ | ------------------- |
| Go         | `commonpb "example.com/gen/common"`        | `commonpb.Address`  |
| C++        | `#include "common/types.h"`                | `::common::Address` |
| Python     | `import common.types as types`             | `types.Address`     |
| TypeScript | `import * as types from '../common/types'` | `types.Address`     |

Go is the one language whose import needs a module path, and `go_package` is the only place a
descriptor carries one. generating Go for a file that references a proto without a `go_package`
option is an error rather than a silently undefined type

Python imports the generated module by its path, so a proto whose path contains a segment that is
not a Python identifier (`my-pkg/types.proto`) cannot be imported by another generated module.
that is reported when it would matter; the other three languages are unaffected

## limitations

- generated Go is not gofmt-formatted; run `gofmt -w` over the output if that matters
- Python module imports assume the output root is on `sys.path`
- C++, Python and TypeScript write an empty `repeated`/`map` field as `[]`/`{}` while Go omits it
  (its tags carry `omitempty`); every generator reads both, so this only shows up when comparing
  encoded bytes
- `ToFile`/`FromFile` (`to_file`/`from_file`, `toFile`/`fromFile`) dispatch on file extension: `.json`, `.yaml`/`.yml`, and `.txtpb`/`.textproto`
- textproto (`.txtpb`) supports standard `field: value` / `msg { ... }` syntax, `#` comments, double-quoted strings, repeated fields as repeated entries, and maps as `field { key: ... value: ... }` blocks (inline `[...]` list shorthand and `<...>` message delimiters are not supported)

## todo

- switch to a faster json/yaml library for C++
- support `oneof` as a tagged union rather than rejecting it
