package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// addTool registers a tool as mcp.AddTool does, with two promises a client can
// rely on across releases. It infers the tool's schemas itself, as the SDK
// would, so the server keeps the tool as clients are offered it: the SDK
// registers a copy.
//
// Its output schema allows properties it does not name. The inferred schema
// closed every object (additionalProperties: false), so adding a field to a
// tool's output broke every client still holding the schema it read when it
// connected: on 2026-10-14 five tools failed with "structured content does not
// match the tool's output schema" in sessions open across a deploy. A field
// added is a field an older client ignores.
//
// And an empty list is [], never null. A nil slice marshals as null, so the
// same field said null in one answer and [] in another.
//
// Its output holds no json.RawMessage. The schema inferred for one is an array
// of bytes, so an answer that carried JSON in it failed validation: a post's
// payload in October, a run's reads, inputs and a request's body on
// 2026-11-05. Decode such JSON into an any.
func addTool[In, Out any](s *Server, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	if t.InputSchema == nil {
		in := reflect.TypeFor[In]()
		if in.Kind() == reflect.Pointer {
			in = in.Elem()
		}
		if in == reflect.TypeFor[any]() {
			t.InputSchema = &jsonschema.Schema{Type: "object"}
		} else {
			schema, err := jsonschema.ForType(in, &jsonschema.ForOptions{})
			if err != nil {
				panic(fmt.Sprintf("input schema for %s: %v", t.Name, err))
			}
			t.InputSchema = schema
		}
	}
	if t.OutputSchema == nil && reflect.TypeFor[Out]() != reflect.TypeFor[any]() {
		schema, err := jsonschema.For[Out](nil)
		if err != nil {
			panic(fmt.Sprintf("output schema for %s: %v", t.Name, err))
		}
		openObjects(schema)
		t.OutputSchema = schema
	}
	if at := rawJSONIn(reflect.TypeFor[Out](), "", map[reflect.Type]bool{}); at != "" {
		panic(fmt.Sprintf("output of %s holds a json.RawMessage or uuid.UUID at %s: decode JSON into an any, give an id as a string", t.Name, at))
	}
	mcp.AddTool(s.mcp, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		res, out, err := h(ctx, req, in)
		return res, emptySlices(out), err
	})
	s.tools = append(s.tools, t)
}

// openObjects lets every object in a schema carry properties the schema does
// not name. An additionalProperties schema that describes a map's values is
// kept; only the "false" that closes a struct goes.
func openObjects(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if ap := s.AdditionalProperties; ap != nil && ap.Not != nil && isEmptySchema(ap.Not) {
		s.AdditionalProperties = nil
	} else {
		openObjects(ap)
	}
	for _, p := range s.Properties {
		openObjects(p)
	}
	openObjects(s.Items)
	for _, list := range [][]*jsonschema.Schema{s.PrefixItems, s.AnyOf, s.OneOf, s.AllOf} {
		for _, sub := range list {
			openObjects(sub)
		}
	}
	for _, d := range s.Defs {
		openObjects(d)
	}
}

// rawJSONIn answers where in t a json.RawMessage is, or "" where there is
// none.
func rawJSONIn(t reflect.Type, at string, seen map[reflect.Type]bool) string {
	// A uuid.UUID is the same trap: its schema is an array of 16 bytes, its
	// JSON a string (ask_agent's exchange, 2026-11-18).
	if t == reflect.TypeFor[json.RawMessage]() || t == reflect.TypeFor[uuid.UUID]() {
		if at == "" {
			return "its root"
		}
		return at
	}
	if seen[t] {
		return ""
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return rawJSONIn(t.Elem(), at+"[]", seen)
	case reflect.Struct:
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			if found := rawJSONIn(f.Type, at+"."+f.Name, seen); found != "" {
				return found
			}
		}
	}
	return ""
}

func isEmptySchema(s *jsonschema.Schema) bool {
	return reflect.DeepEqual(*s, jsonschema.Schema{})
}

// emptySlices returns v with every nil slice inside it, however deep, made
// empty.
func emptySlices[T any](v T) T {
	rv := reflect.ValueOf(&v).Elem()
	fillSlices(rv)
	return v
}

func fillSlices(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			fillSlices(v.Elem())
		}
	case reflect.Interface:
		// An interface holds a copy that cannot be set in place; output
		// types do not use them.
	case reflect.Struct:
		for i := range v.NumField() {
			if f := v.Field(i); f.CanSet() {
				fillSlices(f)
			}
		}
	case reflect.Slice:
		if v.IsNil() {
			if v.CanSet() {
				v.Set(reflect.MakeSlice(v.Type(), 0, 0))
			}
			return
		}
		for i := range v.Len() {
			fillSlices(v.Index(i))
		}
	case reflect.Map:
		// Values in a map are not addressable; output types do not use maps
		// of structs.
	}
}

// AnnounceTools tells every client listening for changes that the list of
// tools may have changed, so it reads the list again.
//
// A client keeps the tools it was given when it connected. After a release
// that changed a tool -- its input, its output, or that it exists -- a client
// connected across the restart went on with the old ones, and a tool whose
// output had grown failed in it until it reconnected. CoDNA keeps no
// sessions, so it cannot know which clients read the old list; it says so to
// everyone listening, a few times after starting, while they reconnect.
// Registering a tool again, unchanged, is what makes the SDK send the
// notification.
func (s *Server) AnnounceTools() { s.addWhoami() }
