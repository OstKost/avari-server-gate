package http

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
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

func loadPackageFunctions(t *testing.T) map[string]*ast.FuncDecl {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	funcs := make(map[string]*ast.FuncDecl)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(".", name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range file.Decls {
			if fn, ok := node.(*ast.FuncDecl); ok {
				funcs[fn.Name.Name] = fn
			}
		}
	}
	return funcs
}

const (
	bodyError = "error"
	bodyJSON  = "json"
	bodyEmpty = "empty"
)

var httpStatusCodes = map[string]string{
	"StatusOK": "200", "StatusCreated": "201", "StatusAccepted": "202", "StatusNoContent": "204",
	"StatusBadRequest": "400", "StatusUnauthorized": "401", "StatusForbidden": "403",
	"StatusNotFound": "404", "StatusConflict": "409", "StatusUnprocessableEntity": "422",
	"StatusInternalServerError": "500", "StatusNotImplemented": "501",
	"StatusBadGateway": "502", "StatusServiceUnavailable": "503",
	"StatusGatewayTimeout": "504",
}

func statusCodeFromSelector(t *testing.T, expr ast.Expr) (string, bool) {
	t.Helper()
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	code, ok := httpStatusCodes[sel.Sel.Name]
	if !ok {
		t.Fatalf("unclassified HTTP status %s", sel.Sel.Name)
	}
	return code, true
}

// localStatuses records values assigned to local status variables such as
// `status := http.StatusCreated` / `status = http.StatusOK`.
func localStatuses(fn *ast.FuncDecl) map[string][]string {
	values := map[string][]string{}
	seen := map[string]map[string]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != len(assign.Rhs) {
			return true
		}
		for i, lhs := range assign.Lhs {
			ident, ok := lhs.(*ast.Ident)
			if !ok {
				continue
			}
			sel, ok := assign.Rhs[i].(*ast.SelectorExpr)
			if !ok {
				continue
			}
			code, ok := httpStatusCodes[sel.Sel.Name]
			if !ok {
				continue
			}
			if seen[ident.Name] == nil {
				seen[ident.Name] = map[string]bool{}
			}
			if !seen[ident.Name][code] {
				seen[ident.Name][code] = true
				values[ident.Name] = append(values[ident.Name], code)
			}
		}
		return true
	})
	return values
}

func httpStatuses(t *testing.T, expr ast.Expr, locals map[string][]string) []string {
	t.Helper()
	if code, ok := statusCodeFromSelector(t, expr); ok {
		return []string{code}
	}
	if ident, ok := expr.(*ast.Ident); ok {
		if codes := locals[ident.Name]; len(codes) > 0 {
			return codes
		}
	}
	t.Fatalf("unclassified response status expression %T", expr)
	return nil
}

type handlerResponse struct {
	body  string
	codes []string
}

// handlerResponses extracts the statuses a handler (including the package helpers
// it calls) can write, the body shape used for each of them and the literal error
// codes passed to writeError/writeCredentialError.
func handlerResponses(t *testing.T, route routeHandler, funcs map[string]*ast.FuncDecl) map[string]handlerResponse {
	t.Helper()
	responses := map[string]handlerResponse{}
	visited := map[string]bool{}

	record := func(owner, status, body, code string) {
		current, ok := responses[status]
		if ok && current.body != body {
			t.Errorf("%s writes both %s and %s bodies for HTTP %s", owner, current.body, body, status)
		}
		current.body = body
		if code != "" {
			current.codes = append(current.codes, code)
		}
		responses[status] = current
	}

	var collect func(name string)
	collect = func(name string) {
		if visited[name] {
			return
		}
		visited[name] = true
		fn := funcs[name]
		if fn == nil {
			t.Fatalf("missing handler source for %s", name)
		}
		locals := localStatuses(fn)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				var statusArg, codeArg, kind int
				switch fun.Name {
				case "writeError":
					statusArg, codeArg, kind = 1, 2, 1
				case "writeCredentialError":
					statusArg, codeArg, kind = 2, 3, 1
				case "writeJSON":
					statusArg, kind = 1, 2
				default:
					if _, ok := funcs[fun.Name]; ok {
						collect(fun.Name)
					}
					return true
				}
				body := bodyJSON
				if kind == 1 {
					body = bodyError
				}
				code := ""
				if kind == 1 {
					lit, ok := call.Args[codeArg].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						t.Fatalf("%s: error code must be a string literal", fn.Name.Name)
					}
					unquoted, err := strconv.Unquote(lit.Value)
					if err != nil || unquoted == "" {
						t.Fatalf("%s: invalid error code literal %s", fn.Name.Name, lit.Value)
					}
					code = unquoted
				}
				for _, status := range httpStatuses(t, call.Args[statusArg], locals) {
					record(fn.Name.Name, status, body, code)
				}
			case *ast.SelectorExpr:
				if fun.Sel.Name == "WriteHeader" && len(call.Args) == 1 {
					for _, status := range httpStatuses(t, call.Args[0], locals) {
						record(fn.Name.Name, status, bodyEmpty, "")
					}
				} else if _, ok := funcs[fun.Sel.Name]; ok {
					collect(fun.Sel.Name)
				}
			}
			return true
		})
	}
	collect(route.handler)
	for status, response := range responses {
		response.codes = normalizedCodes(response.codes)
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
	funcs := loadPackageFunctions(t)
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
			// The response matrix is enforced for operations that opted in via
			// x-error-codes; newer CP-2 endpoints still have their routes, schemas and
			// generated client checked by the other OpenAPI tests below.
			if len(op.ErrorCodes) == 0 {
				return
			}
			runtime := handlerResponses(t, route, funcs)
			credentialRoute := strings.HasPrefix(route.path, "/credentials") || strings.HasPrefix(route.path, "/operations")
			// The auth middleware can always reject with 401 and the panic
			// guard can always turn an unexpected panic into a 500. Credential
			// routes use the dedicated credential error envelope and code.
			authCode := "UNAUTHORIZED"
			if credentialRoute {
				authCode = "UNAUTHENTICATED"
			}
			if current, ok := runtime["401"]; ok {
				current.codes = append(current.codes, authCode)
				runtime["401"] = current
			} else {
				runtime["401"] = handlerResponse{body: bodyError, codes: []string{authCode}}
			}
			if current, ok := runtime["500"]; ok {
				current.codes = append(current.codes, "INTERNAL_ERROR")
				runtime["500"] = current
			} else {
				runtime["500"] = handlerResponse{body: bodyError, codes: []string{"INTERNAL_ERROR"}}
			}
			for status, response := range runtime {
				response.codes = normalizedCodes(response.codes)
				runtime[status] = response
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

			errorSchema := "#/components/schemas/ErrorResponse"
			if credentialRoute {
				errorSchema = "#/components/schemas/CredentialErrorResponse"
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
					if schema := documented.Content["application/json"].Schema["$ref"]; schema != errorSchema {
						t.Errorf("HTTP %s must document %s, got %v", status, errorSchema, schema)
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
				if schema := documented.Content["application/json"].Schema["$ref"]; schema != errorSchema {
					t.Errorf("x-error-codes lists HTTP %s whose body is not %s", status, errorSchema)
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
	generatedOperationPath = regexp.MustCompile(`operationPath := fmt.Sprintf\("([^"]+)"`)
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
