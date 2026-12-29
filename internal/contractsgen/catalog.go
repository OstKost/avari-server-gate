// Package contractsgen loads the canonical protocol catalog and renders the
// generated protocol constants and OpenAPI enum patches shared by all layers.
package contractsgen

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Catalog is the canonical api/protocols.yaml document.
type Catalog struct {
	Version   int           `yaml:"version"`
	Routes    []RouteDef    `yaml:"routes"`
	Protocols []ProtocolDef `yaml:"protocols"`
}

// RouteDef describes one canonical profile route.
type RouteDef struct {
	ID    string `yaml:"id"`
	Label string `yaml:"label"`
}

// ProtocolDef describes one protocol contract entry.
type ProtocolDef struct {
	ID                    string   `yaml:"id"`
	DisplayName           string   `yaml:"display_name"`
	ShortName             string   `yaml:"short_name"`
	ProfileCode           string   `yaml:"profile_code"`
	CredentialAPI         *bool    `yaml:"credential_api"`
	Routes                []string `yaml:"routes"`
	Capabilities          []string `yaml:"capabilities"`
	DefaultMaxCredentials int      `yaml:"default_max_credentials"`
	Formats               []string `yaml:"formats"`
	ProbePorts            []int    `yaml:"probe_ports"`
	ProbeAliases          []string `yaml:"probe_aliases"`
}

var (
	idRE        = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	profileCode = regexp.MustCompile(`^[a-z0-9]{2,15}$`)
)

// Load reads and validates the catalog from path.
func Load(path string) (*Catalog, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return Parse(raw)
}

// Parse decodes and validates catalog YAML.
func Parse(raw []byte) (*Catalog, error) {
	var c Catalog
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("decode protocol catalog: %w", err)
	}
	var trailing any
	switch err := dec.Decode(&trailing); {
	case errors.Is(err, io.EOF):
	case err == nil:
		return nil, errors.New("protocol catalog must contain one YAML document")
	default:
		return nil, fmt.Errorf("decode trailing protocol catalog document: %w", err)
	}
	for i := range c.Protocols {
		p := &c.Protocols[i]
		if p.DisplayName == "" {
			p.DisplayName = p.ID
		}
		if p.ShortName == "" {
			p.ShortName = p.ID
		}
		if p.ProfileCode == "" {
			p.ProfileCode = p.ID
		}
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// CredentialAPIEnabled reports whether the protocol belongs to the generic
// credential/profile API. Missing credential_api defaults to true so a new
// catalog entry only needs an adapter unless it is explicitly excluded.
func (p ProtocolDef) CredentialAPIEnabled() bool {
	return p.CredentialAPI == nil || *p.CredentialAPI
}

// Validate rejects malformed or ambiguous catalog entries.
func (c *Catalog) Validate() error {
	if c.Version != 1 {
		return fmt.Errorf("protocol catalog version must be 1, got %d", c.Version)
	}
	if len(c.Routes) == 0 {
		return errors.New("protocol catalog must define at least one route")
	}
	if len(c.Protocols) == 0 {
		return errors.New("protocol catalog must define at least one protocol")
	}
	routes := map[string]bool{}
	for i, r := range c.Routes {
		if !idRE.MatchString(r.ID) {
			return fmt.Errorf("routes[%d]: invalid id %q", i, r.ID)
		}
		if strings.TrimSpace(r.Label) == "" {
			return fmt.Errorf("routes[%d]: label is required", i)
		}
		if routes[r.ID] {
			return fmt.Errorf("routes[%d]: duplicate id %q", i, r.ID)
		}
		routes[r.ID] = true
	}
	allProtocolIDs := map[string]bool{}
	for _, p := range c.Protocols {
		allProtocolIDs[p.ID] = true
	}
	protocols := map[string]bool{}
	codes := map[string]string{}
	formats := map[string]bool{}
	globalAliases := map[string]bool{}
	for i, p := range c.Protocols {
		if !idRE.MatchString(p.ID) {
			return fmt.Errorf("protocols[%d]: invalid id %q", i, p.ID)
		}
		if protocols[p.ID] {
			return fmt.Errorf("protocols[%d]: duplicate id %q", i, p.ID)
		}
		protocols[p.ID] = true
		if strings.TrimSpace(p.DisplayName) == "" || strings.TrimSpace(p.ShortName) == "" {
			return fmt.Errorf("protocols[%d] (%s): display_name and short_name are required", i, p.ID)
		}
		if !profileCode.MatchString(p.ProfileCode) {
			return fmt.Errorf("protocols[%d] (%s): invalid profile_code %q", i, p.ID, p.ProfileCode)
		}
		if prev, ok := codes[p.ProfileCode]; ok {
			return fmt.Errorf("protocols[%d] (%s): duplicate profile_code %q shared with %s", i, p.ID, p.ProfileCode, prev)
		}
		codes[p.ProfileCode] = p.ID
		if len(p.Routes) == 0 {
			return fmt.Errorf("protocols[%d] (%s): routes must not be empty", i, p.ID)
		}
		seenRoutes := map[string]bool{}
		for _, route := range p.Routes {
			if !routes[route] {
				return fmt.Errorf("protocols[%d] (%s): unknown route %q", i, p.ID, route)
			}
			if seenRoutes[route] {
				return fmt.Errorf("protocols[%d] (%s): duplicate route %q", i, p.ID, route)
			}
			seenRoutes[route] = true
		}
		if len(p.Capabilities) == 0 {
			return fmt.Errorf("protocols[%d] (%s): capabilities must not be empty", i, p.ID)
		}
		seenCaps := map[string]bool{}
		for _, capability := range p.Capabilities {
			if !idRE.MatchString(capability) {
				return fmt.Errorf("protocols[%d] (%s): invalid capability %q", i, p.ID, capability)
			}
			if seenCaps[capability] {
				return fmt.Errorf("protocols[%d] (%s): duplicate capability %q", i, p.ID, capability)
			}
			seenCaps[capability] = true
		}
		if p.CredentialAPIEnabled() && p.DefaultMaxCredentials <= 0 {
			return fmt.Errorf("protocols[%d] (%s): default_max_credentials must be positive for credential_api", i, p.ID)
		}
		if !p.CredentialAPIEnabled() && p.DefaultMaxCredentials != 0 {
			return fmt.Errorf("protocols[%d] (%s): default_max_credentials must be 0 when credential_api is false", i, p.ID)
		}
		if p.CredentialAPIEnabled() && len(p.Formats) == 0 {
			return fmt.Errorf("protocols[%d] (%s): credential_api protocol must define at least one format", i, p.ID)
		}
		for _, format := range p.Formats {
			if !idRE.MatchString(format) {
				return fmt.Errorf("protocols[%d] (%s): invalid format %q", i, p.ID, format)
			}
			if formats[format] {
				return fmt.Errorf("protocols[%d] (%s): duplicate format %q", i, p.ID, format)
			}
			formats[format] = true
		}
		for _, port := range p.ProbePorts {
			if port < 1 || port > 65535 {
				return fmt.Errorf("protocols[%d] (%s): invalid probe port %d", i, p.ID, port)
			}
		}
		for _, alias := range p.ProbeAliases {
			if !idRE.MatchString(alias) || allProtocolIDs[alias] || globalAliases[alias] {
				return fmt.Errorf("protocols[%d] (%s): invalid or duplicate probe alias %q", i, p.ID, alias)
			}
			globalAliases[alias] = true
		}
	}
	if len(c.CredentialProtocols()) == 0 {
		return errors.New("protocol catalog must define at least one credential_api protocol")
	}
	return nil
}

// Role returns the protocol with the given id, if present.
func (c *Catalog) Protocol(id string) (ProtocolDef, bool) {
	for _, p := range c.Protocols {
		if p.ID == id {
			return p, true
		}
	}
	return ProtocolDef{}, false
}

// RouteIDs returns canonical route ids in catalog order.
func (c *Catalog) RouteIDs() []string {
	out := make([]string, 0, len(c.Routes))
	for _, r := range c.Routes {
		out = append(out, r.ID)
	}
	return out
}

// CredentialProtocols returns credential-api protocol definitions in catalog order.
func (c *Catalog) CredentialProtocols() []ProtocolDef {
	out := make([]ProtocolDef, 0, len(c.Protocols))
	for _, p := range c.Protocols {
		if p.CredentialAPIEnabled() {
			out = append(out, p)
		}
	}
	return out
}

// CredentialProtocolIDs returns credential-api protocol ids in catalog order.
func (c *Catalog) CredentialProtocolIDs() []string {
	defs := c.CredentialProtocols()
	out := make([]string, 0, len(defs))
	for _, p := range defs {
		out = append(out, p.ID)
	}
	return out
}

// CascadeRouteID resolves the cascade route id from the catalog routes list.
// The human-facing label is the semantic marker; the id fallback keeps older
// catalogs usable when the label was localized or omitted.
func (c *Catalog) CascadeRouteID() string {
	for _, r := range c.Routes {
		if strings.EqualFold(r.Label, "Cascade") {
			return r.ID
		}
	}
	for _, r := range c.Routes {
		if strings.EqualFold(r.ID, "cascade") {
			return r.ID
		}
	}
	return ""
}

// CascadeProtocolIDs returns credential-api protocols that support the cascade route.
func (c *Catalog) CascadeProtocolIDs() []string {
	cascadeRoute := c.CascadeRouteID()
	out := []string{}
	if cascadeRoute == "" {
		return out
	}
	for _, p := range c.CredentialProtocols() {
		for _, route := range p.Routes {
			if route == cascadeRoute {
				out = append(out, p.ID)
				break
			}
		}
	}
	return out
}

// CredentialFormats returns all formats declared by credential-api protocols.
func (c *Catalog) CredentialFormats() []string {
	out := []string{}
	for _, p := range c.CredentialProtocols() {
		out = append(out, p.Formats...)
	}
	return out
}

// CredentialProtocolDescription builds the tool/manifest protocol description
// sentence from catalog IDs and display names.
func (c *Catalog) CredentialProtocolDescription() string {
	parts := make([]string, 0)
	for _, p := range c.CredentialProtocols() {
		label := p.ID
		if !strings.EqualFold(p.DisplayName, p.ID) {
			label += " (" + p.DisplayName + ")"
		}
		parts = append(parts, label)
	}
	return sentenceList(parts)
}

func quote(s string) string { return strconv.Quote(s) }

func formatBracket(values []string) string {
	return "[" + strings.Join(values, ", ") + "]"
}
