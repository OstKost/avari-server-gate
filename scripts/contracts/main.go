package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"avari-server-gate/internal/contractsgen"
)

const (
	oapiCodegenVersion = "v2.5.1"
	oapiCodegenPkg     = "github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@" + oapiCodegenVersion
)

var protocolTargets = []struct {
	path        string
	packageName string
}{
	{"internal/protocolcatalog/protocols.gen.go", "protocolcatalog"},
	{"control-plane/internal/protocolcatalog/protocols.gen.go", "protocolcatalog"},
	{"mcp/internal/protocolcatalog/protocols.gen.go", "protocolcatalog"},
}

var openAPITargets = []string{
	"api/openapi.yaml",
	"api/gate-credentials.openapi.yaml",
	"api/control-plane.openapi.yaml",
}

var manifestTargets = []string{
	"mcp/api/tools-v1.json",
	"mcp/api/tools-v2.json",
}

func main() {
	root := flag.String("root", ".", "repository root")
	check := flag.Bool("check", false, "verify generated artifacts without writing them")
	flag.Parse()
	if err := run(*root, *check); err != nil {
		fmt.Fprintln(os.Stderr, "contracts generation failed:", err)
		os.Exit(1)
	}
	if *check {
		fmt.Println("Generated contracts are up to date.")
	} else {
		fmt.Println("Generated protocol constants, Gate clients and web types.")
	}
}

func run(root string, check bool) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	catalog, err := contractsgen.Load(filepath.Join(absRoot, "api", "protocols.yaml"))
	if err != nil {
		return err
	}
	if err := syncProtocolArtifacts(absRoot, catalog, check); err != nil {
		return err
	}
	if err := syncOpenAPICatalogs(absRoot, catalog, check); err != nil {
		return err
	}
	if err := syncMCPManifests(absRoot, catalog, check); err != nil {
		return err
	}
	if err := requireWebGenerator(absRoot); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "avari-contracts-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := syncExternalGenerator(absRoot, check, tmp, "internal/gateclient/client.gen.go", ".", oapiCodegenArgs("internal/gateclient/client.gen.go")); err != nil {
		return err
	}
	if err := syncExternalGenerator(absRoot, check, tmp, "control-plane/internal/gate/generated/client.gen.go", ".", oapiCodegenConfigArgs("control-plane/internal/gate/generated/client.gen.go")); err != nil {
		return err
	}
	if err := syncExternalGenerator(absRoot, check, tmp, "web/src/generated/control-plane.d.ts", ".", webTypeArgs("web/src/generated/control-plane.d.ts")); err != nil {
		return err
	}
	return nil
}

func requireWebGenerator(root string) error {
	path := filepath.Join(root, "web", "node_modules", ".bin", "openapi-typescript")
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("web/node_modules/.bin/openapi-typescript is missing; run `cd web && npm ci` before make generate-contracts/check-generated")
	}
	return nil
}

func oapiCodegenArgs(output string) []string {
	return []string{
		"go", "run", oapiCodegenPkg,
		"-generate", "types,client",
		"-package", "gateclient",
		"-o", output,
		"api/openapi.yaml",
	}
}

func oapiCodegenConfigArgs(output string) []string {
	return []string{
		"go", "run", oapiCodegenPkg,
		"-config", "control-plane/internal/gate/generated/oapi-codegen.yaml",
		"-o", output,
		"api/openapi.yaml",
	}
}

func webTypeArgs(output string) []string {
	return []string{
		"web/node_modules/.bin/openapi-typescript",
		"api/control-plane.openapi.yaml",
		"-o", output,
	}
}

func syncProtocolArtifacts(root string, catalog *contractsgen.Catalog, check bool) error {
	ts := contractsgen.RenderTSProtocols(catalog)
	files := map[string][]byte{"web/src/generated/protocols.ts": ts}
	for _, target := range protocolTargets {
		rendered, err := contractsgen.RenderGoProtocols(catalog, target.packageName)
		if err != nil {
			return err
		}
		files[target.path] = rendered
	}
	return syncFiles(root, check, files)
}

func syncOpenAPICatalogs(root string, catalog *contractsgen.Catalog, check bool) error {
	files := map[string][]byte{}
	for _, rel := range openAPITargets {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return fmt.Errorf("read %s: %w", rel, err)
		}
		patched, err := contractsgen.PatchOpenAPIForFile(catalog, rel, raw)
		if err != nil {
			return fmt.Errorf("patch %s: %w", rel, err)
		}
		files[rel] = patched
	}
	return syncFiles(root, check, files)
}

func syncMCPManifests(root string, catalog *contractsgen.Catalog, check bool) error {
	files := make(map[string][]byte, len(manifestTargets))
	for _, rel := range manifestTargets {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return fmt.Errorf("read %s: %w", rel, err)
		}
		patched, err := contractsgen.PatchMCPManifest(catalog, raw)
		if err != nil {
			return fmt.Errorf("patch %s: %w", rel, err)
		}
		files[rel] = patched
	}
	return syncFiles(root, check, files)
}

func syncFiles(root string, check bool, files map[string][]byte) error {
	var drift []string
	for rel, expected := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if check {
			actual, err := os.ReadFile(path)
			if err != nil {
				drift = append(drift, fmt.Sprintf("%s: %v", rel, err))
				continue
			}
			if !bytes.Equal(actual, expected) {
				drift = append(drift, rel)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, expected, 0o644); err != nil {
			return err
		}
	}
	if len(drift) > 0 {
		return fmt.Errorf("generated contract artifacts are stale: %s; run make generate-contracts", strings.Join(sorted(drift), ", "))
	}
	return nil
}

func syncExternalGenerator(root string, check bool, tmp, rel, cwd string, args []string) error {
	output := filepath.Join(root, filepath.FromSlash(rel))
	if check {
		output = filepath.Join(tmp, strings.ReplaceAll(rel, "/", "_"))
	}
	commandArgs := append([]string{}, args...)
	// Replace the final output argument with the requested target.
	for i := range commandArgs {
		if commandArgs[i] == "-o" && i+1 < len(commandArgs) {
			commandArgs[i+1] = output
		}
	}
	cmd := exec.Command(commandArgs[0], commandArgs[1:]...)
	cmd.Dir = filepath.Join(root, filepath.FromSlash(cwd))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s generator failed: %v: %s", rel, err, strings.TrimSpace(stderr.String()))
	}
	if !check {
		return nil
	}
	expected, err := os.ReadFile(output)
	if err != nil {
		return fmt.Errorf("read generated %s: %w", rel, err)
	}
	actual, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return fmt.Errorf("read committed %s: %w", rel, err)
	}
	if !bytes.Equal(actual, expected) {
		return fmt.Errorf("%s is out of date; run make generate-contracts", rel)
	}
	return nil
}

func sorted(values []string) []string {
	out := append([]string(nil), values...)
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
