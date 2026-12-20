package http

import (
	"go/ast"
	"go/parser"
	"go/token"
	"gopkg.in/yaml.v3"
	"os"
	"reflect"

	"avari-server-gate/internal/service"
	"strconv"
	"strings"
	"testing"
)

func TestOpenAPIRoutesMatchRouter(t *testing.T) {
	data, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths    map[string]map[string]any `yaml:"paths"`
		Security []map[string]any          `yaml:"security"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Security) == 0 {
		t.Fatal("global bearer authentication missing")
	}
	spec := map[string]bool{}
	for path, ops := range doc.Paths {
		for method := range ops {
			switch strings.ToLower(method) {
			case "get", "post", "put", "patch", "delete":
				spec[strings.ToUpper(method)+" /v1"+path] = true
				op, ok := ops[method].(map[string]any)
				if !ok {
					t.Errorf("invalid operation %s %s", method, path)
					continue
				}
				responses, ok := op["responses"].(map[string]any)
				if !ok || responses["401"] == nil {
					t.Errorf("missing 401 response for %s %s", method, path)
				}
			}
		}
	}
	file, err := parser.ParseFile(token.NewFileSet(), "server.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "HandleFunc" {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok {
			return true
		}
		route, err := strconv.Unquote(lit.Value)
		if err == nil && strings.Contains(route, " /v1/") {
			routes[route] = true
		}
		return true
	})
	for route := range routes {
		if !spec[route] {
			t.Errorf("router route missing from OpenAPI: %s", route)
		}
	}
	for route := range spec {
		if !routes[route] {
			t.Errorf("OpenAPI route missing from router: %s", route)
		}
	}
}

func TestOpenAPISchemasMatchProtocolTypes(t *testing.T) {
	data, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]map[string]any `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err = yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	checks := map[string]any{"HysteriaStatus": service.HysteriaStatus{}, "HysteriaConfig": service.HysteriaConfig{}, "HysteriaExport": service.HysteriaClientExport{}, "AWGStatus": service.AmneziaWGStatus{}, "AWGInstallResult": service.AmneziaWGInstallResult{}, "AWGClient": service.AmneziaWGClient{}, "VlessStatus": service.VlessStatus{}, "VlessConfig": service.VlessConfig{}, "VlessExport": service.VlessClientExport{}, "VlessClientProfile": service.VlessClient{}}
	statusProps, _ := doc.Components.Schemas["StatusResponse"]["properties"].(map[string]any)
	statusType := reflect.TypeOf(service.StatusResult{})
	for i := 0; i < statusType.NumField(); i++ {
		field := strings.Split(statusType.Field(i).Tag.Get("json"), ",")[0]
		if _, ok := statusProps[field]; !ok {
			t.Errorf("StatusResponse missing %s", field)
		}
	}
	for name, value := range checks {
		schema := doc.Components.Schemas[name]
		props, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Errorf("%s has no properties", name)
			continue
		}
		typ := reflect.TypeOf(value)
		expected := map[string]bool{}
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			field := strings.Split(f.Tag.Get("json"), ",")[0]
			if field == "" || field == "-" {
				continue
			}
			expected[field] = true
			property, ok := props[field].(map[string]any)
			if !ok {
				t.Errorf("%s missing %s", name, field)
				continue
			}
			want := ""
			switch f.Type.Kind() {
			case reflect.String:
				want = "string"
			case reflect.Bool:
				want = "boolean"
			case reflect.Int:
				want = "integer"
			case reflect.Slice:
				want = "array"
			}
			if property["type"] != want {
				t.Errorf("%s.%s type = %v, want %s", name, field, property["type"], want)
			}
		}
		for field := range props {
			if !expected[field] {
				t.Errorf("%s has unexpected field %s", name, field)
			}
		}
	}
}
func TestOpenAPIReferencesResolve(t *testing.T) {
	data, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err = yaml.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	var visit func(any)
	visit = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			for k, item := range v {
				if k == "$ref" {
					ref, ok := item.(string)
					if !ok || !strings.HasPrefix(ref, "#/") {
						t.Errorf("unsupported reference %v", item)
						continue
					}
					var at any = root
					for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
						m, ok := at.(map[string]any)
						if !ok {
							at = nil
							break
						}
						at = m[part]
					}
					if at == nil {
						t.Errorf("unresolved reference %s", ref)
					}
				} else {
					visit(item)
				}
			}
		case []any:
			for _, item := range v {
				visit(item)
			}
		}
	}
	visit(root)
}

func TestProtocolSuccessSchemasAndErrorCodes(t *testing.T) {
	data, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err = yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ path, method, code, schema string }{
		{"/hysteria/config", "get", "200", "HysteriaConfig"}, {"/hysteria/config", "put", "200", "ActionResponse"}, {"/hysteria/export", "get", "200", "HysteriaExport"},
		{"/amneziawg/status", "get", "200", "AWGStatus"}, {"/amneziawg/clients", "post", "200", "AWGClient"}, {"/amneziawg/clients/{name}", "get", "200", "AWGClient"},
		{"/vless/status", "get", "200", "VlessStatus"}, {"/vless/config", "get", "200", "VlessConfig"}, {"/vless/clients", "post", "201", "VlessClientProfile"}, {"/vless/clients/{name}", "get", "200", "VlessClientProfile"},
	}
	for _, tc := range cases {
		op, ok := doc.Paths[tc.path][tc.method].(map[string]any)
		if !ok {
			t.Errorf("missing operation %s %s", tc.method, tc.path)
			continue
		}
		resp, ok := op["responses"].(map[string]any)
		if !ok {
			t.Errorf("responses missing %s", tc.path)
			continue
		}
		success, ok := resp[tc.code].(map[string]any)
		if !ok {
			t.Errorf("success missing %s", tc.path)
			continue
		}
		content, _ := success["content"].(map[string]any)
		jsonContent, _ := content["application/json"].(map[string]any)
		schema, _ := jsonContent["schema"].(map[string]any)
		if schema["$ref"] != "#/components/schemas/"+tc.schema {
			t.Errorf("unexpected success schema for %s %s: %v", tc.method, tc.path, schema)
		}
		if resp["401"] == nil {
			t.Errorf("missing 401 for %s", tc.path)
		}
	}
	for _, path := range []string{"/amneziawg/clients/{name}", "/vless/clients/{name}"} {
		op, _ := doc.Paths[path]["get"].(map[string]any)
		responses, _ := op["responses"].(map[string]any)
		if responses["404"] == nil {
			t.Errorf("missing 404 for %s", path)
		}
	}
}
