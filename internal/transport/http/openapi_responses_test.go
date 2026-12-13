package http

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestOpenAPIResponseMatrixMatchesHandlers keeps the published error matrix honest:
// every status the runtime can emit must be documented with the right body shape.
// Documenting extra future statuses is allowed; omitting a runtime status is drift.

type openAPIResponse struct {
	Ref     string `yaml:"$ref"`
	Content map[string]struct {
		Schema map[string]any `yaml:"schema"`
	} `yaml:"content"`
}

type openAPIOperation struct {
	Responses map[string]openAPIResponse `yaml:"responses"`
}

type openAPIDocument struct {
	Paths map[string]map[string]openAPIOperation `yaml:"paths"`
	// path items also carry "parameters" which is not an operation.
	Components struct {
		Responses map[string]openAPIResponse `yaml:"responses"`
	} `yaml:"components"`
}

func loadOpenAPIDocument(t *testing.T) openAPIDocument {
	t.Helper()
	data, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Paths      map[string]map[string]yaml.Node `yaml:"paths"`
		Components struct {
			Responses map[string]openAPIResponse `yaml:"responses"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	doc := openAPIDocument{Components: raw.Components}
	doc.Paths = make(map[string]map[string]openAPIOperation, len(raw.Paths))
	for path, values := range raw.Paths {
		doc.Paths[path] = make(map[string]openAPIOperation, len(values))
		for method, node := range values {
			switch method {
			case "get", "post", "put", "patch", "delete":
			default:
				continue
			}
			var operation openAPIOperation
			if err := node.Decode(&operation); err != nil {
				t.Fatalf("%s %s: %v", method, path, err)
			}
			doc.Paths[path][method] = operation
		}
	}
	return doc
}

func (doc openAPIDocument) resolve(response openAPIResponse) openAPIResponse {
	if response.Ref == "" {
		return response
	}
	return doc.Components.Responses[strings.TrimPrefix(response.Ref, "#/components/responses/")]
}

type routeHandler struct {
	method, path, handler string
}

func registeredRoutes(t *testing.T) []routeHandler {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "server.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var routes []routeHandler
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "HandleFunc" {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		handler, named := call.Args[1].(*ast.SelectorExpr)
		if !ok || !named {
			return true
		}
		route, err := strconv.Unquote(lit.Value)
		if err != nil || !strings.Contains(route, " /v1/") {
			return true
		}
		method, path, _ := strings.Cut(route, " ")
		routes = append(routes, routeHandler{method: method, path: strings.TrimPrefix(path, "/v1"), handler: handler.Sel.Name})
		return true
	})
	sort.Slice(routes, func(i, j int) bool {
		if routes[i].path == routes[j].path {
			return routes[i].method < routes[j].method
		}
		return routes[i].path < routes[j].path
	})
	return routes
}

const (
	bodyError = "error"
	bodyJSON  = "json"
	bodyEmpty = "empty"
)

func httpStatusName(t *testing.T, expr ast.Expr) string {
	t.Helper()
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		t.Fatalf("unclassified response status expression")
	}
	codes := map[string]string{
		"StatusOK": "200", "StatusCreated": "201", "StatusAccepted": "202", "StatusNoContent": "204",
		"StatusBadRequest": "400", "StatusUnauthorized": "401", "StatusForbidden": "403",
		"StatusNotFound": "404", "StatusConflict": "409", "StatusUnprocessableEntity": "422",
		"StatusInternalServerError": "500", "StatusNotImplemented": "501",
		"StatusBadGateway": "502", "StatusServiceUnavailable": "503",
	}
	code, ok := codes[sel.Sel.Name]
	if !ok {
		t.Fatalf("unclassified HTTP status %s", sel.Sel.Name)
	}
	return code
}

func handlerResponses(t *testing.T, fn *ast.FuncDecl) map[string]string {
	t.Helper()
	responses := map[string]string{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			var bodyIndex int
			var kind string
			switch fun.Name {
			case "writeError":
				bodyIndex, kind = 1, bodyError
			case "writeJSON":
				bodyIndex, kind = 1, bodyJSON
			default:
				return true
			}
			responses[httpStatusName(t, call.Args[bodyIndex])] = kind
		case *ast.SelectorExpr:
			if fun.Sel.Name == "WriteHeader" && len(call.Args) == 1 {
				responses[httpStatusName(t, call.Args[0])] = bodyEmpty
			}
		}
		return true
	})
	return responses
}

func TestOpenAPIResponseMatrixMatchesHandlers(t *testing.T) {
	doc := loadOpenAPIDocument(t)
	file, err := parser.ParseFile(token.NewFileSet(), "handlers.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	funcs := make(map[string]*ast.FuncDecl)
	for _, node := range file.Decls {
		if fn, ok := node.(*ast.FuncDecl); ok {
			funcs[fn.Name.Name] = fn
		}
	}
	routes := registeredRoutes(t)
	if len(routes) == 0 {
		t.Fatal("no runtime routes discovered")
	}
	for _, route := range routes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			op, ok := doc.Paths[route.path][strings.ToLower(route.method)]
			if !ok {
				t.Fatalf("runtime route is not documented")
			}
			fn := funcs[route.handler]
			if fn == nil {
				t.Fatalf("missing handler source for %s", route.handler)
			}
			runtime := handlerResponses(t, fn)
			// The auth middleware can always reject with 401 and the panic
			// guard can always turn an unexpected panic into a 500.
			runtime["401"] = bodyError
			runtime["500"] = bodyError

			statuses := make([]string, 0, len(runtime))
			for status := range runtime {
				statuses = append(statuses, status)
			}
			sort.Strings(statuses)
			for _, status := range statuses {
				documented, ok := op.Responses[status]
				if !ok {
					t.Errorf("runtime HTTP %s is not documented", status)
					continue
				}
				documented = doc.resolve(documented)
				switch runtime[status] {
				case bodyEmpty:
					if status != "204" || len(documented.Content) != 0 {
						t.Errorf("HTTP %s must be an empty 204 response", status)
					}
				case bodyError:
					if schema := documented.Content["application/json"].Schema["$ref"]; schema != "#/components/schemas/ErrorResponse" {
						t.Errorf("HTTP %s must document ErrorResponse, got %v", status, schema)
					}
				case bodyJSON:
					if len(documented.Content["application/json"].Schema) == 0 {
						t.Errorf("HTTP %s must document a JSON body schema", status)
					}
				}
			}
			for status, response := range op.Responses {
				if len(doc.resolve(response).Content) == 0 && status != "204" {
					t.Errorf("documented HTTP %s has no JSON body schema", status)
				}
			}
		})
	}
}
