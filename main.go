package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/pluginpb"

	"protoc-gen-struct/generator"
	"protoc-gen-struct/generator/language"
	"protoc-gen-struct/validator"
)

// main runs the protoc plugin entry point, reading a CodeGeneratorRequest from stdin and writing a CodeGeneratorResponse to stdout
//
// side effects:
// - reads stdin and writes serialized response to stdout
// - terminates the process via log.Fatalf on I/O or protobuf marshal/unmarshal failure
func main() {
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		log.Fatalf("failed to read stdin: %v", err)
	}

	var req pluginpb.CodeGeneratorRequest
	if err := proto.Unmarshal(input, &req); err != nil {
		log.Fatalf("failed to unmarshal request: %v", err)
	}

	resp, err := generateCode(&req)
	if err != nil {
		resp = &pluginpb.CodeGeneratorResponse{Error: proto.String(err.Error())}
	}

	output, err := proto.Marshal(resp)
	if err != nil {
		log.Fatalf("failed to marshal response: %v", err)
	}
	if _, err := os.Stdout.Write(output); err != nil {
		log.Fatalf("failed to write stdout: %v", err)
	}
}

// generateCode validates the request and generates output files for every requested proto in the target language
//
// req: protoc CodeGeneratorRequest containing descriptors, requested files, and plugin options
//
// resp: CodeGeneratorResponse populated with generated files and supported feature flags
//
// error: validation error, missing language parameter, or code generation failure
func generateCode(req *pluginpb.CodeGeneratorRequest) (*pluginpb.CodeGeneratorResponse, error) {
	if err := validator.ValidateRequest(req); err != nil {
		return nil, fmt.Errorf("validation failed: %w", err)
	}

	lang := extractLanguage(req.GetParameter())
	if lang == "" {
		return nil, fmt.Errorf("language not specified in parameter")
	}

	resp := &pluginpb.CodeGeneratorResponse{
		SupportedFeatures: proto.Uint64(uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL)),
	}
	registry := language.NewTypeRegistry(req.ProtoFile, req.FileToGenerate)

	for _, protoFile := range req.ProtoFile {
		if !slices.Contains(req.FileToGenerate, protoFile.GetName()) {
			continue
		}
		content, filename, err := generator.Generate(protoFile, registry, lang)
		if err != nil {
			return nil, fmt.Errorf("failed to generate %s for %s: %w", lang, protoFile.GetName(), err)
		}
		resp.File = append(resp.File, &pluginpb.CodeGeneratorResponse_File{
			Name:    proto.String(filename),
			Content: proto.String(content),
		})
	}
	return resp, nil
}

// extractLanguage parses the target language from a plugin parameter (bare name or lang=/language= key)
//
// param: raw plugin parameter string
//
// lang: extracted language name, or empty string if not specified
func extractLanguage(param string) string {
	for _, opt := range strings.Split(param, ",") {
		if opt = strings.TrimSpace(opt); opt == "" {
			continue
		}
		if key, val, ok := strings.Cut(opt, "="); !ok {
			return opt
		} else if key == "lang" || key == "language" {
			return val
		}
	}
	return ""
}
