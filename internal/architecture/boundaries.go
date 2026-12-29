// Package architecture contains lightweight import-boundary checks for the
// Gate package layout. It has no runtime dependencies and is only used by
// architecture tests.
package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const ModulePath = "avari-server-gate"

// Violation describes one forbidden dependency edge.
type Violation struct {
	Package string
	Target  string
	Rule    string
}

var protocolPackages = map[string]bool{
	ModulePath + "/internal/protocol/mieru":    true,
	ModulePath + "/internal/protocol/hysteria": true,
	ModulePath + "/internal/protocol/awg":      true,
	ModulePath + "/internal/protocol/vless":    true,
}

var wireUpFunctions = map[string]bool{
	"NewAdminService":                 true,
	"NewAdminServiceWithDependencies": true,
	"NewAWGSplitObserver":             true,
	"NewAWGSplitObserverWithPaths":    true,
	"NewCascadeController":            true,
	"NewCascadeMonitor":               true,
	"NewCascadeStore":                 true,
	"NewCredentialService":            true,
	"NewCredentialStore":              true,
	"NewInstallerService":             true,
	"NewLogsService":                  true,
	"NewSelfUpdater":                  true,
	"NewSystemAmneziaWGController":    true,
	"NewSystemCascadeActuator":        true,
	"NewSystemCascadeProbe":           true,
	"NewSystemCredentialAdapters":     true,
	"NewSystemCredentialService":      true,
	"NewSystemHysteriaController":     true,
	"NewSystemMitaController":         true,
	"NewSystemVlessController":        true,
	"NewUsageCollector":               true,
}

// WireCall is one call site of a composition or wiring constructor.
type WireCall struct {
	Package           string // caller package path relative to the module root
	Enclosing         string // enclosing top-level function or method name
	Function          string // called constructor name
	TargetPackage     string // imported package path relative to root; empty for same-package calls
	ForwardingWrapper bool   // enclosing function is a single-return forwarding wrapper with the same name
}

// CheckProtocolImports validates that protocol packages do not depend on each
// other, on the service facade, or on the HTTP transport layer. Imports are
// keyed by full import path; values contain full imported paths. Aliases do not
// affect the extracted path.
func CheckProtocolImports(imports map[string][]string) []Violation {
	var violations []Violation
	for pkg, targets := range imports {
		if !protocolPackages[pkg] {
			continue
		}
		for _, target := range targets {
			switch {
			case strings.HasPrefix(target, ModulePath+"/internal/protocol/") && target != pkg:
				violations = append(violations, Violation{Package: pkg, Target: target, Rule: "protocol packages must not depend on each other"})
			case target == ModulePath+"/internal/transport/http":
				violations = append(violations, Violation{Package: pkg, Target: target, Rule: "protocol packages must not depend on HTTP transport"})
			case target == ModulePath+"/internal/service":
				violations = append(violations, Violation{Package: pkg, Target: target, Rule: "protocol packages must not depend on the service facade"})
			}
		}
	}
	return sortViolations(violations)
}

// CheckWireUpCallers is the simple caller-map check kept for focused tests.
// Every non-cmd caller is a violation.
func CheckWireUpCallers(callers map[string][]string) []Violation {
	var violations []Violation
	for caller, functions := range callers {
		if strings.HasPrefix(caller, "cmd/") {
			continue
		}
		for _, function := range functions {
			if !wireUpFunctions[function] {
				continue
			}
			violations = append(violations, Violation{
				Package: ModulePath + "/" + caller,
				Target:  function,
				Rule:    "composition wiring must only happen in cmd",
			})
		}
	}
	return sortViolations(violations)
}

// CheckWireUpCallSites validates composition wiring with import resolution.
// Real wiring calls may only occur in cmd. The only non-cmd calls accepted are
// forwarding facade wrappers in internal/service and constructor-to-constructor
// delegation inside an implementation package's own constructor.
func CheckWireUpCallSites(calls []WireCall) []Violation {
	var violations []Violation
	for _, call := range calls {
		if strings.HasPrefix(call.Package, "cmd/") {
			continue
		}
		if call.Package == "internal/service" && call.ForwardingWrapper && call.Enclosing == call.Function {
			continue
		}
		if call.TargetPackage == "" && call.Package != "internal/service" && wireUpFunctions[call.Enclosing] {
			continue
		}
		target := call.TargetPackage
		if target == "" {
			target = call.Package
		}
		rule := "composition wiring must only happen in cmd"
		if call.Package == "internal/service" {
			target = call.Function
		} else {
			target = ModulePath + "/" + target + "." + call.Function
		}
		violations = append(violations, Violation{
			Package: ModulePath + "/" + call.Package,
			Target:  target,
			Rule:    rule,
		})
	}
	return sortViolations(violations)
}

func sortViolations(violations []Violation) []Violation {
	sort.Slice(violations, func(i, j int) bool {
		if violations[i].Package != violations[j].Package {
			return violations[i].Package < violations[j].Package
		}
		if violations[i].Target != violations[j].Target {
			return violations[i].Target < violations[j].Target
		}
		return violations[i].Rule < violations[j].Rule
	})
	return violations
}

// ScanImports parses Gate Go files under cmd/ and internal/ and returns their
// imports grouped by full module package path. Test files are included when
// includeTests is true.
func ScanImports(root string, includeTests bool) (map[string][]string, error) {
	imports := make(map[string][]string)
	for _, top := range []string{"cmd", "internal"} {
		base := filepath.Join(root, top)
		if _, err := os.Stat(base); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				if entry.Name() == "testdata" || entry.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(entry.Name(), ".go") {
				return nil
			}
			if !includeTests && strings.HasSuffix(entry.Name(), "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			pkg := ModulePath + "/" + filepath.ToSlash(filepath.Dir(rel))
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				imported, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				imports[pkg] = appendUnique(imports[pkg], imported)
			}
			sort.Strings(imports[pkg])
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return imports, nil
}

// ScanWireUpCalls finds unresolved calls to composition constructors grouped
// by caller package relative to root. It is a convenience view for tests that
// do not need import alias resolution; production checks use
// ScanWireUpCallSites.
func ScanWireUpCalls(root string) (map[string][]string, error) {
	calls, err := ScanWireUpCallSites(root)
	if err != nil {
		return nil, err
	}
	callers := make(map[string][]string)
	for _, call := range calls {
		callers[call.Package] = appendUnique(callers[call.Package], call.Function)
	}
	for pkg := range callers {
		sort.Strings(callers[pkg])
	}
	return callers, nil
}

// ScanWireUpCallSites resolves imports and enclosing functions in non-test
// Gate files under cmd/ and internal/ and returns calls to wiring constructors.
func ScanWireUpCallSites(root string) ([]WireCall, error) {
	var calls []WireCall
	for _, top := range []string{"cmd", "internal"} {
		base := filepath.Join(root, top)
		if _, err := os.Stat(base); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				if entry.Name() == "testdata" || entry.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				return nil
			}
			pkgRel, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			pkgRel = filepath.ToSlash(pkgRel)
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			aliases := make(map[string]string)
			var dotImports []string
			for _, spec := range file.Imports {
				imported, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				if spec.Name != nil {
					switch spec.Name.Name {
					case "_":
						continue
					case ".":
						dotImports = append(dotImports, imported)
						continue
					default:
						aliases[spec.Name.Name] = imported
						continue
					}
				}
				aliases[pathpkg.Base(imported)] = imported
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				forwarding := isForwardingWrapper(fn)
				ast.Inspect(fn.Body, func(node ast.Node) bool {
					call, ok := node.(*ast.CallExpr)
					if !ok {
						return true
					}
					name, imported, ok := resolveCall(call, aliases, dotImports)
					if !ok || !wireUpFunctions[name] {
						return true
					}
					target := moduleRelative(imported)
					calls = append(calls, WireCall{
						Package:           pkgRel,
						Enclosing:         fn.Name.Name,
						Function:          name,
						TargetPackage:     target,
						ForwardingWrapper: forwarding,
					})
					return true
				})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return calls, nil
}

func isForwardingWrapper(fn *ast.FuncDecl) bool {
	if fn.Body == nil || len(fn.Body.List) != 1 {
		return false
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok {
		return false
	}
	name, ok := calledFunctionName(call)
	return ok && name == fn.Name.Name
}

func calledFunctionName(call *ast.CallExpr) (string, bool) {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return fun.Name, true
	case *ast.SelectorExpr:
		return fun.Sel.Name, true
	default:
		return "", false
	}
}

func resolveCall(call *ast.CallExpr, aliases map[string]string, dotImports []string) (string, string, bool) {
	name, imported, ok := resolveCallNameWithAlias(call, aliases)
	if !ok {
		return "", "", false
	}
	if imported != "" {
		if !strings.HasPrefix(imported, ModulePath+"/") && imported != ModulePath {
			return "", "", false
		}
		return name, imported, true
	}
	if len(dotImports) > 0 {
		for _, dot := range dotImports {
			if strings.HasPrefix(dot, ModulePath+"/") || dot == ModulePath {
				return name, dot, true
			}
		}
	}
	return name, "", true
}

func resolveCallNameWithAlias(call *ast.CallExpr, aliases map[string]string) (string, string, bool) {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return fun.Name, "", true
	case *ast.SelectorExpr:
		ident, ok := fun.X.(*ast.Ident)
		if !ok {
			return "", "", false
		}
		imported, ok := aliases[ident.Name]
		if !ok {
			return "", "", false
		}
		return fun.Sel.Name, imported, true
	default:
		return "", "", false
	}
}

func moduleRelative(importPath string) string {
	if importPath == "" {
		return ""
	}
	if strings.HasPrefix(importPath, ModulePath+"/") {
		return strings.TrimPrefix(importPath, ModulePath+"/")
	}
	return importPath
}

func appendUnique(list []string, value string) []string {
	for _, item := range list {
		if item == value {
			return list
		}
	}
	return append(list, value)
}
