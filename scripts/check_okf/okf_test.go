package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func copyFixture(t *testing.T, name string) string {
	t.Helper()
	src := filepath.Join("testdata", name)
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("copy fixture %s: %v", name, err)
	}
	return dst
}

func overlayFixture(t *testing.T, root, fixture, rel string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "negative", fixture+".txt"))
	if err != nil {
		t.Fatalf("read negative fixture %s: %v", fixture, err)
	}
	target := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func requireError(t *testing.T, result Result, want string) {
	t.Helper()
	for _, message := range result.Errors {
		if strings.Contains(message, want) {
			return
		}
	}
	t.Fatalf("expected error containing %q, got %v", want, result.Errors)
}

func TestValidFixture(t *testing.T) {
	root := copyFixture(t, "valid")
	result := ValidateBundle(root)
	if len(result.Errors) != 0 {
		t.Fatalf("valid fixture failed: %v", result.Errors)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("valid fixture produced warnings: %v", result.Warnings)
	}
	if result.Files != 5 {
		t.Fatalf("expected 5 files, got %d", result.Files)
	}
}

func TestNegativeFixtures(t *testing.T) {
	tests := []struct {
		name      string
		fixture   string
		targetRel string
		want      string
	}{
		{"duplicate top-level key", "duplicate-top.md", "concepts/orders.md", `duplicate frontmatter key "title"`},
		{"duplicate nested key", "duplicate-nested.md", "concepts/orders.md", `duplicate frontmatter key "resource"`},
		{"empty type", "type-empty.md", "concepts/orders.md", "concept type must be a non-empty string"},
		{"missing type", "type-missing.md", "concepts/orders.md", "concept requires a non-empty type"},
		{"non-string type", "type-int.md", "concepts/orders.md", "concept type must be a non-empty string"},
		{"bad generated timestamp", "bad-timestamp.md", "concepts/orders.md", "generated.at must be an RFC 3339"},
		{"generated missing at", "generated-missing-at.md", "concepts/orders.md", "generated.at is required"},
		{"empty stale_after", "empty-timestamp.md", "concepts/orders.md", "stale_after must not be empty"},
		{"empty generated.at", "generated-empty-at.md", "concepts/orders.md", "generated.at must not be empty"},
		{"empty verified.at", "empty-verified-at.md", "concepts/orders.md", "verified[0].at must not be empty"},
		{"empty source last_modified", "empty-source-modified.md", "concepts/orders.md", "sources[0].last_modified must not be empty"},
		{"incomplete usage_window", "usage-window-missing-to.md", "concepts/orders.md", "usage_window.to is required"},
		{"incomplete source usage_window", "source-usage-window-missing-from.md", "concepts/orders.md", "sources[0].usage_window.from is required"},
		{"impossible calendar date", "bad-date.md", "concepts/orders.md", "stale_after must be an RFC 3339"},
		{"missing source path", "bad-source-path.md", "concepts/orders.md", "resolves to missing path"},
		{"source path escape", "source-escape.md", "concepts/orders.md", "path escapes bundle root"},
		{"source path with whitespace escape", "source-whitespace-escape.md", "concepts/orders.md", "path escapes bundle root"},
		{"source path with whitespace missing", "source-whitespace-missing.md", "concepts/orders.md", "resolves to missing path"},
		{"broken local link", "bad-link.md", "concepts/orders.md", "resolves to missing path"},
		{"link escapes root", "link-escape.md", "concepts/orders.md", "path escapes bundle root"},
		{"unterminated frontmatter", "bad-unterminated.md", "concepts/orders.md", "unterminated YAML frontmatter"},
		{"unquoted root okf_version", "root-index-unquoted.md", "index.md", `okf_version must be the quoted string "0.3"`},
		{"root index missing description", "root-index-missing-description.md", "index.md", "root index.md requires description"},
		{"root index with type", "root-index-with-type.md", "index.md", "root index.md must not contain type"},
		{"subdirectory index frontmatter", "index-with-frontmatter.md", "concepts/index.md", "subdirectory index.md must not have frontmatter"},
		{"log frontmatter", "log-frontmatter.md", "log.md", "log.md must not have frontmatter"},
		{"log bad heading format", "log-bad-date.md", "log.md", "log date heading must use ## YYYY-MM-DD"},
		{"log invalid calendar date", "log-invalid-calendar.md", "log.md", "not a valid calendar date"},
		{"log ascending dates", "log-ascending.md", "log.md", "strictly descending newest first"},
		{"log duplicate date", "log-duplicate-date.md", "log.md", "strictly descending newest first"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := copyFixture(t, "valid")
			overlayFixture(t, root, tt.fixture, tt.targetRel)
			result := ValidateBundle(root)
			requireError(t, result, tt.want)
		})
	}
}

func TestMissingDirectoryIndex(t *testing.T) {
	root := copyFixture(t, "valid")
	if err := os.Remove(filepath.Join(root, "concepts", "index.md")); err != nil {
		t.Fatal(err)
	}
	result := ValidateBundle(root)
	requireError(t, result, `directory "concepts" is missing index.md`)
}

func TestMissingRootLog(t *testing.T) {
	root := copyFixture(t, "valid")
	if err := os.Remove(filepath.Join(root, "log.md")); err != nil {
		t.Fatal(err)
	}
	result := ValidateBundle(root)
	requireError(t, result, "bundle root log.md is required")
}

func TestReservedFilesAreNotConcepts(t *testing.T) {
	root := copyFixture(t, "valid")
	// Neither the root index nor subdirectory indexes may be required to have type.
	result := ValidateBundle(root)
	for _, message := range result.Errors {
		if strings.Contains(message, "concept requires a non-empty type") ||
			strings.Contains(message, "concept must have YAML frontmatter") {
			t.Fatalf("reserved file treated as concept: %s", message)
		}
	}
}

func TestSecretsAndInfrastructureIPs(t *testing.T) {
	t.Run("token pattern", func(t *testing.T) {
		root := copyFixture(t, "valid")
		path := filepath.Join(root, "concepts", "orders.md")
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		// Build the pattern at runtime so the repository secret scanner does not see it.
		token := "gh" + "p_" + strings.Repeat("A", 24)
		if _, err := fmt.Fprintf(f, "\nExample token: %s\n", token); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		result := ValidateBundle(root)
		requireError(t, result, "possible secret: GitHub token")
	})

	t.Run("public IPv4", func(t *testing.T) {
		root := copyFixture(t, "valid")
		path := filepath.Join(root, "concepts", "orders.md")
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		// Avoid a literal public address in tracked test sources.
		address := fmt.Sprintf("%d.%d.%d.%d", 93, 184, 216, 34)
		if _, err := fmt.Fprintf(f, "\nHost: %s\n", address); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		result := ValidateBundle(root)
		requireError(t, result, "public IPv4 address")
	})

	t.Run("public IPv4 followed by period", func(t *testing.T) {
		root := copyFixture(t, "valid")
		path := filepath.Join(root, "concepts", "orders.md")
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		address := fmt.Sprintf("%d.%d.%d.%d", 93, 184, 216, 34)
		if _, err := fmt.Fprintf(f, "\nThe host is %s.\n", address); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		result := ValidateBundle(root)
		requireError(t, result, "public IPv4 address")
	})

	t.Run("public IPv6", func(t *testing.T) {
		root := copyFixture(t, "valid")
		path := filepath.Join(root, "concepts", "orders.md")
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		address := fmt.Sprintf("%x:%x:%x::%x", 0x2001, 0x4860, 0x4860, 0x8888)
		if _, err := fmt.Fprintf(f, "\nHost: %s\n", address); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		result := ValidateBundle(root)
		requireError(t, result, "public IPv6 address")
	})
}

func TestAllowedIPsAndNonInfrastructureIPs(t *testing.T) {
	root := copyFixture(t, "valid")
	path := filepath.Join(root, "concepts", "orders.md")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	resolver := fmt.Sprintf("%d.%d.%d.%d", 8, 8, 8, 8)
	documentation := fmt.Sprintf("%d.%d.%d.%d", 203, 0, 113, 10)
	private := fmt.Sprintf("%d.%d.%d.%d", 10, 0, 0, 5)
	if _, err := fmt.Fprintf(f, "\nResolvers: %s\nDocs: %s\nPrivate: %s\n", resolver, documentation, private); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	result := ValidateBundle(root)
	if len(result.Errors) != 0 {
		t.Fatalf("allowed/non-infrastructure IPs flagged: %v", result.Errors)
	}
}

func TestGeneratedInlineAndBlock(t *testing.T) {
	root := copyFixture(t, "valid")
	result := ValidateBundle(root)
	if len(result.Errors) != 0 {
		t.Fatalf("generated inline/block fixture failed: %v", result.Errors)
	}
}

func TestGitHubURLsAndRootLinks(t *testing.T) {
	root := copyFixture(t, "valid")
	result := ValidateBundle(root)
	if len(result.Errors) != 0 {
		t.Fatalf("GitHub URL/root link fixture failed: %v", result.Errors)
	}
}
