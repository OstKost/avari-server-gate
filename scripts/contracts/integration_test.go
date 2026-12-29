//go:build contracts_integration

package main

import (
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const syntheticProtocolYAML = `  - id: testproto
    display_name: Test Protocol
    short_name: Test
    profile_code: tp
    credential_api: true
    routes: [direct]
    capabilities: [credential_api, test_capability]
    default_max_credentials: 25
    formats: [testproto_uri]
    probe_ports: [9443]
`

// copyFile copies one regular file from src to dst and creates parent dirs.
func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

// unrelatedLocalFile excludes hidden files, local artifacts and temp files from
// the isolated repository copy used for synthetic generation.
func unrelatedLocalFile(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.HasPrefix(part, ".") ||
			part == "node_modules" || part == "dist" || part == "coverage" ||
			strings.HasSuffix(part, ".local") ||
			strings.HasSuffix(part, ".tmp") ||
			strings.HasSuffix(part, ".log") ||
			strings.HasSuffix(part, "~") ||
			strings.Contains(part, ".local.") {
			return true
		}
	}
	return false
}

// copyTree copies only files accepted by keep from src into dst. Hidden and
// unrelated local files are never copied.
func copyTree(t *testing.T, src, dst string, keep func(rel string, entry fs.DirEntry) bool) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel != "." && unrelatedLocalFile(rel) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !entry.Type().IsRegular() || !keep(rel, entry) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
	if err != nil {
		t.Fatalf("copy %s -> %s: %v", src, dst, err)
	}
}

func keepControlPlaneFile(rel string) bool {
	rel = filepath.ToSlash(rel)
	if rel == "gate/generated/oapi-codegen.yaml" {
		return true
	}
	switch filepath.Ext(rel) {
	case ".go", ".sql":
		return true
	default:
		return false
	}
}

func keepWebFile(rel string) bool {
	ext := filepath.Ext(rel)
	switch ext {
	case ".ts", ".tsx", ".css", ".json", ".svg", ".webp", ".woff2":
		return true
	default:
		return false
	}
}

func runCommand(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s in %s failed: %v\n%s", name, strings.Join(args, " "), dir, err, out)
	}
}

func TestSyntheticCatalogEndToEndGenerationTypecheckAndAvailability(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()

	// Copy only the contract inputs and code needed by the synthetic build;
	// unrelated local files from the working tree stay out of the temp copy.
	for _, rel := range []string{
		"api/protocols.yaml",
		"api/openapi.yaml",
		"api/gate-credentials.openapi.yaml",
		"api/control-plane.openapi.yaml",
	} {
		keepIfExists := filepath.Join(root, filepath.FromSlash(rel))
		if _, err := os.Stat(keepIfExists); err != nil {
			t.Fatalf("required repo file %s: %v", rel, err)
		}
		copyFile(t, keepIfExists, filepath.Join(tmp, filepath.FromSlash(rel)))
	}
	for _, rel := range []string{"go.mod", "go.sum"} {
		copyFile(t, filepath.Join(root, rel), filepath.Join(tmp, rel))
	}
	for _, rel := range []string{"mcp/api/tools-v1.json", "mcp/api/tools-v2.json"} {
		copyFile(t, filepath.Join(root, filepath.FromSlash(rel)), filepath.Join(tmp, filepath.FromSlash(rel)))
	}
	for _, rel := range []string{
		"control-plane/go.mod",
		"control-plane/go.sum",
		"control-plane/migrations/embed.go",
	} {
		copyFile(t, filepath.Join(root, filepath.FromSlash(rel)), filepath.Join(tmp, filepath.FromSlash(rel)))
	}
	copyTree(t, filepath.Join(root, "control-plane", "migrations"), filepath.Join(tmp, "control-plane", "migrations"),
		func(rel string, entry fs.DirEntry) bool { return strings.HasSuffix(rel, ".sql") })
	copyTree(t, filepath.Join(root, "control-plane", "internal"), filepath.Join(tmp, "control-plane", "internal"),
		func(rel string, _ fs.DirEntry) bool { return keepControlPlaneFile(rel) })

	for _, rel := range []string{"src", "tests", "mock"} {
		copyTree(t, filepath.Join(root, "web", rel), filepath.Join(tmp, "web", rel),
			func(rel string, entry fs.DirEntry) bool { return keepWebFile(rel) })
	}
	for _, rel := range []string{"package.json", "tsconfig.json", "vite.config.ts"} {
		copyFile(t, filepath.Join(root, "web", rel), filepath.Join(tmp, "web", rel))
	}
	if err := os.MkdirAll(filepath.Join(tmp, "internal", "gateclient"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "web", "node_modules"), filepath.Join(tmp, "web", "node_modules")); err != nil {
		t.Fatal(err)
	}

	catalogPath := filepath.Join(tmp, "api", "protocols.yaml")
	raw, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalogPath, append(append(raw, '\n'), syntheticProtocolYAML...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(tmp, false); err != nil {
		t.Fatalf("generate contracts for synthetic catalog: %v", err)
	}
	generatedTS, err := os.ReadFile(filepath.Join(tmp, "web", "src", "generated", "protocols.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"testproto"`,
		`"testproto_uri"`,
		`export const CASCADE_ROUTE: Route = "cascade";`,
		`"testproto_uri": "Test Protocol URI"`,
		`"testproto_uri": "uri"`,
		`testproto: ["testproto_uri"]`,
	} {
		if !strings.Contains(string(generatedTS), want) {
			t.Fatalf("synthetic generated protocols.ts missing %q:\n%s", want, generatedTS)
		}
	}
	generatedDTS, err := os.ReadFile(filepath.Join(tmp, "web", "src", "generated", "control-plane.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(generatedDTS), `"testproto"`) || !strings.Contains(string(generatedDTS), `"testproto_uri"`) {
		t.Fatalf("synthetic control-plane.d.ts missing new protocol/format")
	}
	runCommand(t, filepath.Join(tmp, "control-plane"), "go", "test", "./internal/domain/cascade", "-run", "TestAvailabilityEndpointsAndHistory", "-count=1")
	runCommand(t, filepath.Join(tmp, "control-plane"), "go", "test", "./internal/domain/mcp", "-run", "TestAgentAvailabilityIncludesEveryCredentialProtocol", "-count=1")
	runCommand(t, filepath.Join(tmp, "web"), "npm", "run", "typecheck")
}

func TestIntegrationCopyTreeSkipsUnrelatedLocalFiles(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	for _, rel := range []string{
		".DS_Store",
		".env",
		"local.tmp",
		"secret.local",
		"nested/.hidden",
		"nested/keep.ts",
		"keep.ts",
	} {
		path := filepath.Join(src, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	copyTree(t, src, dst, func(rel string, _ fs.DirEntry) bool { return keepWebFile(rel) })
	for _, rel := range []string{"keep.ts", "nested/keep.ts"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("kept file %s missing: %v", rel, err)
		}
	}
	for _, rel := range []string{".DS_Store", ".env", "local.tmp", "secret.local", "nested/.hidden"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(rel))); err == nil {
			t.Fatalf("unrelated local file %s copied into temp tree", rel)
		}
	}
}
