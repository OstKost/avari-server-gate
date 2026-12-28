package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Result is the outcome of validating one OKF bundle.
type Result struct {
	Root     string
	Files    int
	Errors   []string
	Warnings []string
}

type parsedDoc struct {
	hasFrontmatter bool
	unterminated   bool
	frontmatter    *yaml.Node
	body           string
	bodyStartLine  int
}

type validator struct {
	root   string
	files  map[string][]byte
	dirs   map[string]struct{}
	docs   map[string]*parsedDoc
	result Result
}

// ValidateBundle checks the OKF bundle rooted at root without network access.
func ValidateBundle(root string) Result {
	v := &validator{
		root:  root,
		files: make(map[string][]byte),
		dirs:  make(map[string]struct{}),
		docs:  make(map[string]*parsedDoc),
		result: Result{
			Root: root,
		},
	}
	v.collect()
	v.scanForSecrets()
	v.parseAllMarkdown()
	v.validateRootIndex()
	v.validateDirectoryIndexes()
	v.validateLogs()
	v.validateConcepts()
	v.validateLinks()
	sort.Strings(v.result.Errors)
	sort.Strings(v.result.Warnings)
	return v.result
}

func (v *validator) addError(rel string, line int, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if rel != "" {
		if line > 0 {
			msg = fmt.Sprintf("%s:%d: %s", rel, line, msg)
		} else {
			msg = fmt.Sprintf("%s: %s", rel, msg)
		}
	}
	v.result.Errors = append(v.result.Errors, msg)
}

func (v *validator) addWarning(rel string, line int, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if rel != "" {
		if line > 0 {
			msg = fmt.Sprintf("%s:%d: %s", rel, line, msg)
		} else {
			msg = fmt.Sprintf("%s: %s", rel, msg)
		}
	}
	v.result.Warnings = append(v.result.Warnings, msg)
}

func (v *validator) collect() {
	info, err := os.Stat(v.root)
	if err != nil {
		v.addError("", 0, "%v", err)
		return
	}
	if !info.IsDir() {
		v.addError("", 0, "%s is not a directory", v.root)
		return
	}
	rootAbs, err := filepath.Abs(v.root)
	if err != nil {
		v.addError("", 0, "%v", err)
		return
	}
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err == nil {
		rootAbs = rootReal
	}
	v.root = rootAbs
	v.result.Root = rootAbs

	walkErr := filepath.WalkDir(rootAbs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relFS, err := filepath.Rel(rootAbs, p)
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(relFS)
		if rel == "." {
			v.dirs[""] = struct{}{}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(p)
			if err != nil {
				v.addError(rel, 0, "broken symbolic link")
				return nil
			}
			targetRel, err := filepath.Rel(rootAbs, target)
			if err != nil || targetRel == ".." || strings.HasPrefix(targetRel, ".."+string(filepath.Separator)) || filepath.IsAbs(targetRel) {
				v.addError(rel, 0, "symbolic link escapes the bundle root")
				return nil
			}
			targetInfo, err := os.Stat(target)
			if err != nil {
				v.addError(rel, 0, "broken symbolic link")
				return nil
			}
			if targetInfo.IsDir() {
				v.dirs[rel] = struct{}{}
				return nil
			}
			if !targetInfo.Mode().IsRegular() {
				return nil
			}
			data, err := os.ReadFile(target)
			if err != nil {
				v.addError(rel, 0, "cannot read file: %v", err)
				return nil
			}
			v.files[rel] = data
			return nil
		}
		if d.IsDir() {
			v.dirs[rel] = struct{}{}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			v.addError(rel, 0, "cannot read file: %v", err)
			return nil
		}
		v.files[rel] = data
		return nil
	})
	if walkErr != nil {
		v.addError("", 0, "walk bundle: %v", walkErr)
	}
	v.result.Files = len(v.files)
}

func (v *validator) parseAllMarkdown() {
	for _, rel := range v.sortedFiles() {
		if !strings.HasSuffix(rel, ".md") {
			continue
		}
		v.docs[rel] = v.parseDocument(rel)
	}
}

func (v *validator) sortedFiles() []string {
	files := make([]string, 0, len(v.files))
	for rel := range v.files {
		files = append(files, rel)
	}
	sort.Strings(files)
	return files
}

func (v *validator) sortedDirs() []string {
	dirs := make([]string, 0, len(v.dirs))
	for rel := range v.dirs {
		dirs = append(dirs, rel)
	}
	sort.Strings(dirs)
	return dirs
}

func splitLines(text string) []string {
	return strings.Split(text, "\n")
}

func trimCR(line string) string {
	return strings.TrimSuffix(line, "\r")
}

func (v *validator) parseDocument(rel string) *parsedDoc {
	data := v.files[rel]
	doc := &parsedDoc{
		body:          string(data),
		bodyStartLine: 1,
	}
	if !utf8.Valid(data) {
		v.addError(rel, 0, "file is not valid UTF-8")
		return doc
	}
	text := string(data)
	lines := splitLines(text)
	if len(lines) == 0 || trimCR(lines[0]) != "---" {
		return doc
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if trimCR(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end == -1 {
		doc.unterminated = true
		v.addError(rel, 1, "unterminated YAML frontmatter")
		return doc
	}
	doc.hasFrontmatter = true
	doc.body = strings.Join(lines[end+1:], "\n")
	doc.bodyStartLine = end + 2
	fmText := strings.Join(lines[1:end], "\n")
	if strings.TrimSpace(fmText) == "" {
		v.addError(rel, 1, "frontmatter must be a YAML mapping")
		return doc
	}
	dec := yaml.NewDecoder(strings.NewReader(fmText))
	var node yaml.Node
	if err := dec.Decode(&node); err != nil {
		v.addError(rel, 1, "invalid YAML frontmatter: %v", err)
		return doc
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			v.addError(rel, 1, "frontmatter must contain a single YAML document")
		} else {
			v.addError(rel, 1, "invalid YAML frontmatter: %v", err)
		}
		return doc
	}
	if node.Kind != yaml.DocumentNode || len(node.Content) == 0 {
		v.addError(rel, 1, "frontmatter must be a YAML mapping")
		return doc
	}
	root := node.Content[0]
	if root.Kind != yaml.MappingNode {
		v.addError(rel, 1, "frontmatter must be a YAML mapping")
		return doc
	}
	doc.frontmatter = root
	v.checkDuplicateKeys(rel, root, nil)
	return doc
}

func (v *validator) checkDuplicateKeys(rel string, n *yaml.Node, seen map[*yaml.Node]bool) {
	if n == nil {
		return
	}
	if seen == nil {
		seen = make(map[*yaml.Node]bool)
	}
	if seen[n] {
		return
	}
	seen[n] = true
	switch n.Kind {
	case yaml.MappingNode:
		keys := make(map[string]int)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			val := n.Content[i+1]
			if k.Kind != yaml.ScalarNode {
				v.addError(rel, k.Line, "frontmatter mapping key must be a scalar string")
			} else {
				key := k.Value
				if first, ok := keys[key]; ok {
					v.addError(rel, k.Line, "duplicate frontmatter key %q (first used at line %d)", key, first)
				} else {
					keys[key] = k.Line
				}
			}
			v.checkDuplicateKeys(rel, k, seen)
			v.checkDuplicateKeys(rel, val, seen)
		}
	case yaml.SequenceNode:
		for _, child := range n.Content {
			v.checkDuplicateKeys(rel, child, seen)
		}
	case yaml.AliasNode:
		if n.Alias != nil {
			v.checkDuplicateKeys(rel, n.Alias, seen)
		}
	}
}

func (v *validator) validateRootIndex() {
	rel := "index.md"
	if _, ok := v.files[rel]; !ok {
		v.addError(rel, 0, "bundle root index.md is required")
		return
	}
	doc := v.docs[rel]
	if doc == nil {
		return
	}
	if !doc.hasFrontmatter || doc.frontmatter == nil {
		if !doc.unterminated {
			v.addError(rel, 1, "root index.md must have YAML frontmatter")
		}
		return
	}
	m := doc.frontmatter
	version := mapGet(m, "okf_version")
	if version == nil || isNull(version) {
		v.addError(rel, 0, "root index.md requires okf_version: \"0.3\"")
	} else if !isQuotedStringScalar(version) || version.Value != "0.3" {
		v.addError(rel, version.Line, "okf_version must be the quoted string \"0.3\"")
	}
	for _, field := range []string{"title", "description"} {
		n := mapGet(m, field)
		if n == nil || isNull(n) {
			v.addError(rel, 0, "root index.md requires %s", field)
			continue
		}
		if !nonEmptyStringScalar(n) {
			v.addError(rel, n.Line, "root index.md %s must be a non-empty string", field)
		}
	}
	if typ := mapGet(m, "type"); typ != nil {
		v.addError(rel, typ.Line, "root index.md must not contain type")
	}
	if license := mapGet(m, "license"); license != nil && !isNull(license) {
		if !nonEmptyStringScalar(license) {
			v.addError(rel, license.Line, "root index.md license must be a non-empty string")
		} else if looksLikeLocalPath(license.Value) {
			v.validatePathValue(rel, "license", license.Value, true)
		}
	}
}

func (v *validator) validateDirectoryIndexes() {
	for _, dir := range v.sortedDirs() {
		rel := "index.md"
		if dir != "" {
			rel = path.Join(dir, "index.md")
		}
		if _, ok := v.files[rel]; !ok {
			v.addError(rel, 0, "directory %q is missing index.md", dirOrRoot(dir))
			continue
		}
		if dir == "" {
			continue
		}
		doc := v.docs[rel]
		if doc != nil && doc.hasFrontmatter {
			v.addError(rel, 1, "subdirectory index.md must not have frontmatter")
		}
	}
}

func dirOrRoot(dir string) string {
	if dir == "" {
		return "."
	}
	return dir
}

func (v *validator) validateLogs() {
	if _, ok := v.files["log.md"]; !ok {
		v.addError("log.md", 0, "bundle root log.md is required")
	}
	for _, rel := range v.sortedFiles() {
		if path.Base(rel) != "log.md" {
			continue
		}
		doc := v.docs[rel]
		if doc == nil {
			continue
		}
		if doc.hasFrontmatter {
			v.addError(rel, 1, "log.md must not have frontmatter")
		}
		if doc.unterminated {
			// parseDocument already reported the unterminated frontmatter.
			continue
		}
		v.validateLogDates(rel, doc)
	}
}

var logHeadingRE = regexp.MustCompile(`^##\s+(.*?)\s*$`)
var dateOnlyRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func (v *validator) validateLogDates(rel string, doc *parsedDoc) {
	lines := splitLines(doc.body)
	inFence := false
	var fenceChar byte
	fenceLen := 0
	var previous time.Time
	hasPrevious := false
	headings := 0
	for i, raw := range lines {
		line := trimCR(raw)
		if closed, isFence := fenceDelimiter(line); isFence {
			if !inFence {
				inFence = true
				fenceChar = closed
				fenceLen = fenceLength(line)
			} else if closed == fenceChar && fenceLength(line) >= fenceLen && strings.TrimSpace(strings.TrimLeft(line, " \t`~")) == "" {
				inFence = false
				fenceChar = 0
				fenceLen = 0
			}
			continue
		}
		if inFence {
			continue
		}
		if !strings.HasPrefix(line, "##") || strings.HasPrefix(line, "###") {
			continue
		}
		m := logHeadingRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		headings++
		value := strings.TrimSpace(m[1])
		lineNo := doc.bodyStartLine + i
		if !dateOnlyRE.MatchString(value) {
			v.addError(rel, lineNo, "log date heading must use ## YYYY-MM-DD, got %q", value)
			continue
		}
		d, err := time.Parse("2006-01-02", value)
		if err != nil || d.Format("2006-01-02") != value {
			v.addError(rel, lineNo, "log date heading is not a valid calendar date: %q", value)
			continue
		}
		if hasPrevious && !d.Before(previous) {
			v.addError(rel, lineNo, "log dates must be strictly descending newest first: %q is not before %q", value, previous.Format("2006-01-02"))
		}
		previous = d
		hasPrevious = true
	}
	if headings == 0 {
		v.addError(rel, doc.bodyStartLine, "log.md must contain at least one ## YYYY-MM-DD heading")
	}
}

func (v *validator) validateConcepts() {
	for _, rel := range v.sortedFiles() {
		if !strings.HasSuffix(rel, ".md") {
			continue
		}
		base := path.Base(rel)
		if base == "index.md" || base == "log.md" {
			continue
		}
		doc := v.docs[rel]
		if doc == nil {
			continue
		}
		if !doc.hasFrontmatter {
			if !doc.unterminated {
				v.addError(rel, 1, "concept must have YAML frontmatter with a non-empty type")
			}
			continue
		}
		if doc.frontmatter == nil {
			continue
		}
		m := doc.frontmatter
		typeNode := mapGet(m, "type")
		if typeNode == nil || isNull(typeNode) {
			v.addError(rel, 0, "concept requires a non-empty type")
		} else if !nonEmptyStringScalar(typeNode) {
			v.addError(rel, typeNode.Line, "concept type must be a non-empty string")
		}
		v.validateMetadata(rel, m)
	}
}

func (v *validator) validateMetadata(rel string, m *yaml.Node) {
	if generated := mapGet(m, "generated"); generated != nil && !isNull(generated) {
		if generated.Kind != yaml.MappingNode {
			v.addError(rel, generated.Line, "generated must be a mapping with by and at")
		} else {
			by := mapGet(generated, "by")
			if by == nil || isNull(by) || !nonEmptyStringScalar(by) {
				v.addError(rel, generated.Line, "generated.by must be a non-empty actor string")
			}
			if at := mapGet(generated, "at"); at == nil || isNull(at) {
				v.addError(rel, generated.Line, "generated.at is required")
			} else {
				v.validateTimestamp(rel, "generated.at", at)
			}
		}
	}

	if verified := mapGet(m, "verified"); verified != nil && !isNull(verified) {
		events := make([]*yaml.Node, 0, 1)
		switch verified.Kind {
		case yaml.MappingNode:
			events = append(events, verified)
		case yaml.SequenceNode:
			events = append(events, verified.Content...)
		default:
			v.addError(rel, verified.Line, "verified must be a mapping or a list of verification events")
		}
		for i, event := range events {
			if event.Kind != yaml.MappingNode {
				v.addError(rel, event.Line, "verified[%d] must be a mapping with by and at", i)
				continue
			}
			by := mapGet(event, "by")
			if by == nil || isNull(by) || !nonEmptyStringScalar(by) {
				v.addError(rel, event.Line, "verified[%d].by must be a non-empty actor string", i)
			}
			at := mapGet(event, "at")
			if at == nil || isNull(at) {
				v.addError(rel, event.Line, "verified[%d].at is required", i)
			} else {
				v.validateTimestamp(rel, fmt.Sprintf("verified[%d].at", i), at)
			}
		}
	}

	if stale := mapGet(m, "stale_after"); stale != nil && !isNull(stale) {
		v.validateTimestamp(rel, "stale_after", stale)
	}
	if uw := mapGet(m, "usage_window"); uw != nil && !isNull(uw) {
		v.validateUsageWindow(rel, "usage_window", uw)
	}

	if sources := mapGet(m, "sources"); sources != nil && !isNull(sources) {
		entries := make([]*yaml.Node, 0, 1)
		switch sources.Kind {
		case yaml.MappingNode:
			entries = append(entries, sources)
		case yaml.SequenceNode:
			entries = append(entries, sources.Content...)
		default:
			v.addError(rel, sources.Line, "sources must be a mapping or a list of source entries")
		}
		for i, entry := range entries {
			if entry.Kind != yaml.MappingNode {
				v.addError(rel, entry.Line, "sources[%d] must be a mapping", i)
				continue
			}
			resource := mapGet(entry, "resource")
			if resource == nil || isNull(resource) || !nonEmptyStringScalar(resource) {
				v.addError(rel, entry.Line, "sources[%d].resource is required and must be a non-empty string", i)
			} else {
				v.validateSourceResource(rel, fmt.Sprintf("sources[%d].resource", i), resource.Value)
			}
			if author := mapGet(entry, "author"); author != nil && !isNull(author) {
				if !nonEmptyStringScalar(author) {
					v.addError(rel, author.Line, "sources[%d].author must be a non-empty actor string", i)
				}
			}
			if lm := mapGet(entry, "last_modified"); lm != nil && !isNull(lm) {
				v.validateTimestamp(rel, fmt.Sprintf("sources[%d].last_modified", i), lm)
			}
			if uw := mapGet(entry, "usage_window"); uw != nil && !isNull(uw) {
				v.validateUsageWindow(rel, fmt.Sprintf("sources[%d].usage_window", i), uw)
			}
		}
	}

	if resource := mapGet(m, "resource"); resource != nil && !isNull(resource) {
		if !nonEmptyStringScalar(resource) {
			v.addError(rel, resource.Line, "resource must be a non-empty string")
		} else {
			v.validatePathValue(rel, "resource", resource.Value, true)
		}
	}
	for _, field := range []string{"computation", "superseded_by"} {
		if n := mapGet(m, field); n != nil && !isNull(n) {
			if !nonEmptyStringScalar(n) {
				v.addError(rel, n.Line, "%s must be a non-empty path or URI string", field)
			} else {
				v.validatePathValue(rel, field, n.Value, true)
			}
		}
	}
	for _, field := range []string{"executor", "attester"} {
		if n := mapGet(m, field); n != nil && !isNull(n) {
			if n.Kind != yaml.MappingNode {
				v.addError(rel, n.Line, "%s must be a mapping", field)
				continue
			}
			if res := mapGet(n, "resource"); res != nil && !isNull(res) {
				if !nonEmptyStringScalar(res) {
					v.addError(rel, res.Line, "%s.resource must be a non-empty path or URI string", field)
				} else {
					v.validatePathValue(rel, field+".resource", res.Value, true)
				}
			}
		}
	}
}

func (v *validator) validateUsageWindow(rel, field string, n *yaml.Node) {
	if n.Kind != yaml.MappingNode {
		v.addError(rel, n.Line, "%s must be a mapping with from and to", field)
		return
	}
	for _, key := range []string{"from", "to"} {
		child := mapGet(n, key)
		if child == nil || isNull(child) {
			v.addError(rel, n.Line, "%s.%s is required", field, key)
			continue
		}
		v.validateTimestamp(rel, field+"."+key, child)
	}
}

func (v *validator) validateTimestamp(rel, field string, n *yaml.Node) {
	if n.Kind != yaml.ScalarNode {
		v.addError(rel, n.Line, "%s must be an RFC 3339 timestamp", field)
		return
	}
	if n.Tag == "!!null" {
		v.addError(rel, n.Line, "%s must not be empty", field)
		return
	}
	if n.Tag != "!!str" && n.Tag != "!!timestamp" {
		v.addError(rel, n.Line, "%s must be an RFC 3339 timestamp string", field)
		return
	}
	s := strings.TrimSpace(n.Value)
	if s == "" {
		v.addError(rel, n.Line, "%s must not be empty", field)
		return
	}
	if !isValidRFC3339(s) {
		v.addError(rel, n.Line, "%s must be an RFC 3339 date or date-time with offset, got %q", field, s)
	}
}

func isValidRFC3339(s string) bool {
	if dateOnlyRE.MatchString(s) {
		t, err := time.Parse("2006-01-02", s)
		return err == nil && t.Format("2006-01-02") == s
	}
	if !strings.Contains(s, "T") && !strings.Contains(s, "t") {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, strings.Replace(s, "t", "T", 1))
	return err == nil
}

var schemeRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

func hasScheme(value string) bool {
	return schemeRE.MatchString(value)
}

func looksLikeLocalPath(value string) bool {
	if hasScheme(value) {
		return false
	}
	return strings.HasPrefix(value, "/") || strings.HasPrefix(value, "./") || strings.HasPrefix(value, "../") || strings.Contains(value, "/")
}

func (v *validator) validateSourceResource(rel, field, value string) {
	if hasScheme(value) {
		return
	}
	if strings.ContainsAny(value, " \t") && !looksLikeSourcePath(value) {
		// A source may be a scope descriptor rather than a path (§5.1).
		return
	}
	v.validatePathValue(rel, field, value, true)
}

func looksLikeSourcePath(value string) bool {
	if strings.HasPrefix(value, "/") || strings.HasPrefix(value, ".") {
		return true
	}
	if strings.ContainsAny(value, "/\\") {
		return true
	}
	if strings.ContainsAny(value, " \t") {
		switch strings.ToLower(path.Ext(strings.TrimSpace(value))) {
		case ".md", ".sql", ".py", ".yaml", ".yml", ".json", ".txt", ".sh", ".conf", ".toml", ".csv", ".html", ".css", ".js", ".ts":
			return true
		}
	}
	return false
}

var errEscapesRoot = errors.New("path escapes bundle root")

func (v *validator) validatePathValue(rel, field, value string, requireExists bool) {
	target := value
	if idx := strings.IndexAny(target, "#?"); idx >= 0 {
		target = target[:idx]
	}
	if target == "" {
		return
	}
	resolved, err := resolveLocal(rel, target)
	if err != nil {
		v.addError(rel, 0, "%s %q: %v", field, value, err)
		return
	}
	if requireExists {
		if _, ok := v.files[resolved]; !ok {
			if _, isDir := v.dirs[resolved]; !isDir {
				v.addError(rel, 0, "%s %q resolves to missing path %q", field, value, resolved)
			}
		}
	}
}

func resolveLocal(baseFile, target string) (string, error) {
	pathPart := target
	if idx := strings.IndexAny(pathPart, "#?"); idx >= 0 {
		pathPart = pathPart[:idx]
	}
	decoded, err := url.PathUnescape(pathPart)
	if err != nil {
		return "", fmt.Errorf("invalid percent-encoding: %w", err)
	}
	var parts []string
	if strings.HasPrefix(decoded, "/") {
		decoded = strings.TrimLeft(decoded, "/")
	} else {
		dir := path.Dir(baseFile)
		if dir != "." && dir != "" {
			parts = strings.Split(dir, "/")
		}
	}
	for _, seg := range strings.Split(decoded, "/") {
		switch seg {
		case "", ".":
			continue
		case "..":
			if len(parts) == 0 {
				return "", errEscapesRoot
			}
			parts = parts[:len(parts)-1]
		default:
			parts = append(parts, seg)
		}
	}
	return strings.Join(parts, "/"), nil
}

var inlineLinkRE = regexp.MustCompile(`!?\[([^\]]*)\]\(([^)\n]+)\)`)

func (v *validator) validateLinks() {
	for _, rel := range v.sortedFiles() {
		if !strings.HasSuffix(rel, ".md") {
			continue
		}
		doc := v.docs[rel]
		if doc == nil {
			continue
		}
		lines := splitLines(doc.body)
		inFence := false
		var fenceChar byte
		fenceLen := 0
		for i, raw := range lines {
			line := trimCR(raw)
			if ch, isFence := fenceDelimiter(line); isFence {
				if !inFence {
					inFence = true
					fenceChar = ch
					fenceLen = fenceLength(line)
				} else if ch == fenceChar && fenceLength(line) >= fenceLen && strings.TrimSpace(strings.TrimLeft(line, " \t`~")) == "" {
					inFence = false
					fenceChar = 0
					fenceLen = 0
				}
				continue
			}
			if inFence {
				continue
			}
			clean := stripInlineCode(line)
			for _, match := range inlineLinkRE.FindAllStringSubmatch(clean, -1) {
				target := normalizeLinkTarget(match[2])
				v.validateLinkTarget(rel, doc.bodyStartLine+i, target)
			}
		}
	}
}

func fenceDelimiter(line string) (byte, bool) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 {
		return 0, false
	}
	if strings.HasPrefix(trimmed, "```") {
		return '`', true
	}
	if strings.HasPrefix(trimmed, "~~~") {
		return '~', true
	}
	return 0, false
}

func fenceLength(line string) int {
	trimmed := strings.TrimLeft(line, " ")
	count := 0
	var ch byte
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != '`' && trimmed[i] != '~' {
			break
		}
		if ch == 0 {
			ch = trimmed[i]
		}
		if trimmed[i] != ch {
			break
		}
		count++
	}
	return count
}

func stripInlineCode(line string) string {
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		start := i
		for i < len(line) && line[i] == '`' {
			i++
		}
		run := i - start
		search := i
		found := -1
		for search < len(line) {
			if line[search] != '`' {
				search++
				continue
			}
			s := search
			for search < len(line) && line[search] == '`' {
				search++
			}
			if search-s == run {
				found = search
				break
			}
		}
		if found == -1 {
			b.WriteString(line[start:i])
		} else {
			b.WriteString(strings.Repeat(" ", found-start))
			i = found
		}
	}
	return b.String()
}

func normalizeLinkTarget(raw string) string {
	t := strings.TrimSpace(raw)
	if strings.HasPrefix(t, "<") {
		if end := strings.Index(t, ">"); end > 0 {
			return strings.TrimSpace(t[1:end])
		}
	}
	for i := 0; i < len(t); i++ {
		if t[i] == ' ' || t[i] == '\t' {
			return t[:i]
		}
	}
	return t
}

func (v *validator) validateLinkTarget(rel string, line int, target string) {
	if target == "" {
		v.addError(rel, line, "empty inline Markdown link target")
		return
	}
	if strings.HasPrefix(target, "#") {
		return
	}
	if strings.HasPrefix(target, "//") || hasScheme(target) {
		return
	}
	pathPart := target
	if idx := strings.IndexAny(pathPart, "#?"); idx >= 0 {
		pathPart = pathPart[:idx]
	}
	if pathPart == "" {
		return
	}
	resolved, err := resolveLocal(rel, pathPart)
	if err != nil {
		v.addError(rel, line, "local link %q: %v", target, err)
		return
	}
	if _, ok := v.files[resolved]; ok {
		return
	}
	if _, ok := v.dirs[resolved]; ok {
		return
	}
	v.addError(rel, line, "local link %q resolves to missing path %q", target, resolved)
}

// --- frontmatter node helpers ---

func mapGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		if k.Kind == yaml.ScalarNode && k.Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func isNull(n *yaml.Node) bool {
	return n != nil && n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

func nonEmptyStringScalar(n *yaml.Node) bool {
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return false
	}
	return strings.TrimSpace(n.Value) != ""
}

func isQuotedStringScalar(n *yaml.Node) bool {
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return false
	}
	return n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0
}

// --- secret and infrastructure IP scan ---

type secretPattern struct {
	label string
	re    *regexp.Regexp
}

var secretPatterns = []secretPattern{
	{"Telegram bot token", regexp.MustCompile(`\b\d{8,10}:[A-Za-z0-9_-]{35}\b`)},
	{"GitHub token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`)},
	{"AWS access key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"private key", regexp.MustCompile(`-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----`)},
	{"API key", regexp.MustCompile(`\bsk-(?:ant-)?[A-Za-z0-9_-]{20,}\b`)},
	{"Slack token", regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`)},
	{"age secret key", regexp.MustCompile(`\bAGE-SECRET-KEY-1[0-9A-Z]{50,}\b`)},
}

var ipv4CandidateRE = regexp.MustCompile(`(?:[0-9]{1,3}\.){3}[0-9]{1,3}`)
var ipv6CandidateRE = regexp.MustCompile(`(?:[0-9A-Fa-f]{0,4}:){2,7}[0-9A-Fa-f]{0,4}`)

var allowedPublicIPs = map[string]struct{}{
	"1.0.0.1": {},
	"1.1.1.1": {},
	"8.8.4.4": {},
	"8.8.8.8": {},
	"9.9.9.9": {},
}

var nonGlobalCIDRs = mustCIDRs(
	"0.0.0.0/8",
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.0.2.0/24",
	strings.Join([]string{"192", "88", "99", "0"}, ".")+"/24",
	"192.168.0.0/16",
	"198.18.0.0/15",
	"198.51.100.0/24",
	"203.0.113.0/24",
	"240.0.0.0/4",
	"::/128",
	"::1/128",
	"fc00::/7",
	"fe80::/10",
	"2001:db8::/32",
	"2001:10::/28",
	"2001:2::/48",
	"100::/64",
)

func mustCIDRs(values ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(values))
	for _, value := range values {
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			panic(err)
		}
		out = append(out, network)
	}
	return out
}

func isPublicInfrastructureIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if _, ok := allowedPublicIPs[ip.String()]; ok {
		return false
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return false
	}
	for _, network := range nonGlobalCIDRs {
		if network.Contains(ip) {
			return false
		}
	}
	return true
}

func isWordOrDot(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '.'
}

func isWordOrColon(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == ':'
}

func ipv4BoundaryAfter(line string, end int) bool {
	if end >= len(line) {
		return true
	}
	if line[end] == '.' {
		if end+1 >= len(line) {
			return true
		}
		return !isWordOrDot(line[end+1])
	}
	return !isWordOrDot(line[end])
}

func (v *validator) scanForSecrets() {
	for _, rel := range v.sortedFiles() {
		data := v.files[rel]
		if len(data) > 4096 {
			if idx := strings.IndexByte(string(data[:4096]), 0); idx >= 0 {
				continue
			}
		}
		text := string(data)
		for number, line := range splitLines(text) {
			lineNo := number + 1
			for _, pattern := range secretPatterns {
				if pattern.re.MatchString(line) {
					v.addError(rel, lineNo, "possible secret: %s", pattern.label)
				}
			}
			for _, loc := range ipv4CandidateRE.FindAllStringIndex(line, -1) {
				start, end := loc[0], loc[1]
				if start > 0 && isWordOrDot(line[start-1]) {
					continue
				}
				if !ipv4BoundaryAfter(line, end) {
					continue
				}
				if ip := net.ParseIP(line[start:end]); isPublicInfrastructureIP(ip) {
					v.addError(rel, lineNo, "public IPv4 address %s must not appear in the bundle", line[start:end])
				}
			}
			for _, loc := range ipv6CandidateRE.FindAllStringIndex(line, -1) {
				start, end := loc[0], loc[1]
				if start > 0 && isWordOrColon(line[start-1]) {
					continue
				}
				if end < len(line) && isWordOrColon(line[end]) {
					continue
				}
				candidate := line[start:end]
				if !strings.Contains(candidate, ":") {
					continue
				}
				if ip := net.ParseIP(candidate); isPublicInfrastructureIP(ip) {
					v.addError(rel, lineNo, "public IPv6 address %s must not appear in the bundle", candidate)
				}
			}
		}
	}
}
