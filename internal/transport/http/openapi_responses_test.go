package http

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type openAPIResponse struct {
	Ref     string `yaml:"$ref"`
	Content map[string]struct {
		Schema map[string]any `yaml:"schema"`
	} `yaml:"content"`
}

type openAPIOperation struct {
	OperationID string                     `yaml:"operationId"`
	Responses   map[string]openAPIResponse `yaml:"responses"`
	ErrorCodes  map[string][]string        `yaml:"x-error-codes"`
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

type handlerResponse struct {
	body  string
	codes []string
}

// handlerResponses extracts the statuses a handler can write, the body shape used for
// each of them and the literal error codes passed to writeError.
func handlerResponses(t *testing.T, fn *ast.FuncDecl) map[string]handlerResponse {
	t.Helper()
	responses := map[string]handlerResponse{}
	record := func(status, body, code string) {
		current, ok := responses[status]
		if ok && current.body != body {
			t.Errorf("%s writes both %s and %s bodies for HTTP %s", fn.Name.Name, current.body, body, status)
		}
		current.body = body
		if code != "" {
			current.codes = append(current.codes, code)
		}
		responses[status] = current
	}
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
			status := httpStatusName(t, call.Args[bodyIndex])
			code := ""
			if kind == bodyError {
				lit, ok := call.Args[2].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("%s: writeError code must be a string literal", fn.Name.Name)
				}
				unquoted, err := strconv.Unquote(lit.Value)
				if err != nil || unquoted == "" {
					t.Fatalf("%s: invalid error code literal %s", fn.Name.Name, lit.Value)
				}
				code = unquoted
			}
			record(status, kind, code)
		case *ast.SelectorExpr:
			if fun.Sel.Name == "WriteHeader" && len(call.Args) == 1 {
				record(httpStatusName(t, call.Args[0]), bodyEmpty, "")
			}
		}
		return true
	})
	for status, response := range responses {
		sort.Strings(response.codes)
		responses[status] = response
	}
	return responses
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func normalizedCodes(codes []string) []string {
	unique := map[string]bool{}
	for _, code := range codes {
		unique[code] = true
	}
	return sortedKeys(unique)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestOpenAPIResponseMatrixMatchesHandlers keeps the published error matrix honest:
// every status and every error code the runtime can emit must be documented with the
// right body shape, and nothing else may be documented. The auth middleware can always
// reject with 401 and the recovery middleware can always turn an unexpected panic into
// 500, so those two statuses are mandatory for every operation even when the handler
// itself never returns them.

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
			if current, ok := runtime["401"]; ok {
				current.codes = append(current.codes, "UNAUTHORIZED")
				runtime["401"] = current
			} else {
				runtime["401"] = handlerResponse{body: bodyError, codes: []string{"UNAUTHORIZED"}}
			}
			if current, ok := runtime["500"]; ok {
				current.codes = append(current.codes, "INTERNAL_ERROR")
				runtime["500"] = current
			} else {
				runtime["500"] = handlerResponse{body: bodyError, codes: []string{"INTERNAL_ERROR"}}
			}

			statuses := sortedKeys(runtime)
			documented := make([]string, 0, len(op.Responses))
			for status := range op.Responses {
				documented = append(documented, status)
			}
			sort.Strings(documented)
			if !equalStrings(statuses, documented) {
				t.Fatalf("documented statuses %v differ from runtime statuses %v", documented, statuses)
			}

			for status, response := range runtime {
				documented, ok := op.Responses[status]
				if !ok {
					t.Errorf("runtime HTTP %s is not documented", status)
					continue
				}
				documented = doc.resolve(documented)
				switch response.body {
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

			expectedCodes := map[string][]string{}
			for status, response := range runtime {
				if response.body == bodyError {
					expectedCodes[status] = response.codes
				}
			}
			if !equalStrings(sortedKeys(expectedCodes), sortedKeys(op.ErrorCodes)) {
				t.Fatalf("x-error-codes documents %v, runtime can emit %v", sortedKeys(op.ErrorCodes), sortedKeys(expectedCodes))
			}
			for status, codes := range op.ErrorCodes {
				if _, ok := op.Responses[status]; !ok {
					t.Errorf("x-error-codes lists undocumented status %s", status)
				}
				documented := doc.resolve(op.Responses[status])
				if schema := documented.Content["application/json"].Schema["$ref"]; schema != "#/components/schemas/ErrorResponse" {
					t.Errorf("x-error-codes lists HTTP %s whose body is not ErrorResponse", status)
				}
				if want := normalizedCodes(runtime[status].codes); !equalStrings(normalizedCodes(codes), want) {
					t.Errorf("HTTP %s documents codes %v, runtime emits %v", status, codes, want)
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

// TestOpenAPIOperationIDsAreUnique guards the generated client: oapi-codegen derives
// one Go method per operationId, so duplicates silently overwrite each other.
func TestOpenAPIOperationIDsAreUnique(t *testing.T) {
	doc := loadOpenAPIDocument(t)
	seen := map[string]string{}
	for _, path := range sortedKeys(doc.Paths) {
		for _, method := range sortedKeys(doc.Paths[path]) {
			op := doc.Paths[path][method]
			if op.OperationID == "" {
				t.Errorf("%s %s has no operationId", method, path)
				continue
			}
			if previous, ok := seen[op.OperationID]; ok {
				t.Errorf("operationId %q is used by both %s and %s %s", op.OperationID, previous, method, path)
			}
			seen[op.OperationID] = method + " " + path
		}
	}
}

var (
	generatedOperationPath = regexp.MustCompile(`operationPath := fmt\.Sprintf\("([^"]+)"`)
	specPathParameter      = regexp.MustCompile(`\{[^}]+\}`)
)

// normalizeSpecPath rewrites OpenAPI path templates into the printf form used by the
// generated client, so /users/{name} and /users/%s compare equal.
func normalizeSpecPath(path string) string {
	return specPathParameter.ReplaceAllString(path, "%s")
}

// TestGeneratedClientCoversEveryOperation keeps internal/gateclient in sync with the
// specification without needing network access: every documented path must appear in
// the committed generated client, and the client must not carry stale operations.
// Byte-for-byte reproducibility is checked separately with `go generate ./internal/gateclient`.
func TestGeneratedClientCoversEveryOperation(t *testing.T) {
	doc := loadOpenAPIDocument(t)
	data, err := os.ReadFile("../../gateclient/client.gen.go")
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]int{}
	for _, match := range generatedOperationPath.FindAllStringSubmatch(string(data), -1) {
		paths[match[1]]++
	}
	operations := 0
	expectedPaths := map[string]int{}
	for path, methods := range doc.Paths {
		operations += len(methods)
		expectedPaths[normalizeSpecPath(path)] += len(methods)
	}
	for path, count := range expectedPaths {
		if paths[path] != count {
			t.Errorf("generated client has %d operations for %s, specification has %d", paths[path], path, count)
		}
	}
	if got := len(paths); got != len(expectedPaths) {
		t.Errorf("generated client covers %d paths, specification has %d", got, len(expectedPaths))
	}
	total := 0
	for _, count := range paths {
		total += count
	}
	if total != operations {
		t.Errorf("generated client has %d operations, specification has %d", total, operations)
	}
}
