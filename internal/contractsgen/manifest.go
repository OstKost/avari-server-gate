package contractsgen

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// MCPManifest mirrors the versioned MCP tool manifest shape while preserving
// field order when rewritten. Only catalog-backed enum/description fields are
// patched; the tool set and all other schema semantics stay intact.
type MCPManifest struct {
	Manifest string    `json:"manifest"`
	Tools    []MCPTool `json:"tools"`
}

// MCPTool is one manifest tool entry.
type MCPTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations map[string]bool `json:"annotations,omitempty"`
}

type orderedField struct {
	Key   string
	Value any
}

type orderedObject struct {
	Fields []orderedField
}

func (o *orderedObject) get(key string) any {
	for i := range o.Fields {
		if o.Fields[i].Key == key {
			return o.Fields[i].Value
		}
	}
	return nil
}

func (o *orderedObject) set(key string, value any) {
	for i := range o.Fields {
		if o.Fields[i].Key == key {
			o.Fields[i].Value = value
			return
		}
	}
	o.Fields = append(o.Fields, orderedField{Key: key, Value: value})
}

type orderedArray []any

// PatchMCPManifest aligns the protocol and route contract fields of one MCP
// manifest with the catalog without adding or removing public tools. Unknown
// fields and their order are preserved across the rewrite.
func PatchMCPManifest(c *Catalog, content []byte) ([]byte, error) {
	decoded, err := decodeOrderedJSON(content)
	if err != nil {
		return nil, fmt.Errorf("decode MCP manifest: %w", err)
	}
	root, ok := decoded.(*orderedObject)
	if !ok {
		return nil, errors.New("decode MCP manifest: root must be an object")
	}
	manifest, _ := root.get("manifest").(string)
	tools, ok := root.get("tools").(orderedArray)
	if manifest == "" || !ok || len(tools) == 0 {
		return nil, errors.New("MCP manifest must contain manifest name and tools")
	}
	protocols := c.CredentialProtocolIDs()
	routes := c.RouteIDs()
	description := "VPN protocol: " + c.CredentialProtocolDescription() + "."
	patchedProtocol := false
	patchedRoute := false
	for _, rawTool := range tools {
		tool, ok := rawTool.(*orderedObject)
		if !ok {
			continue
		}
		schema, ok := tool.get("inputSchema").(*orderedObject)
		if !ok {
			continue
		}
		properties, ok := schema.get("properties").(*orderedObject)
		if !ok {
			continue
		}
		if protocolProp, ok := properties.get("protocol").(*orderedObject); ok {
			protocolProp.set("enum", orderedStringArray(protocols))
			protocolProp.set("description", description)
			patchedProtocol = true
		}
		if routeProp, ok := properties.get("route").(*orderedObject); ok {
			routeProp.set("enum", orderedStringArray(routes))
			patchedRoute = true
		}
	}
	if !patchedProtocol || !patchedRoute {
		return nil, errors.New("MCP manifest has no protocol/route input schema to patch")
	}
	var out bytes.Buffer
	if err := encodeOrderedJSON(&out, root); err != nil {
		return nil, fmt.Errorf("encode MCP manifest: %w", err)
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func orderedStringArray(values []string) orderedArray {
	out := make(orderedArray, len(values))
	for i, value := range values {
		out[i] = value
	}
	return out
}

func decodeOrderedJSON(content []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.UseNumber()
	value, err := decodeOrderedValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("unexpected trailing JSON value")
		}
		return nil, err
	}
	return value, nil
}

func decodeOrderedValue(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return token, nil
	}
	switch delim {
	case '{':
		obj := &orderedObject{}
		for dec.More() {
			keyToken, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, errors.New("object key must be a string")
			}
			value, err := decodeOrderedValue(dec)
			if err != nil {
				return nil, err
			}
			obj.Fields = append(obj.Fields, orderedField{Key: key, Value: value})
		}
		end, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if end != json.Delim('}') {
			return nil, errors.New("unterminated JSON object")
		}
		return obj, nil
	case '[':
		arr := orderedArray{}
		for dec.More() {
			value, err := decodeOrderedValue(dec)
			if err != nil {
				return nil, err
			}
			arr = append(arr, value)
		}
		end, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if end != json.Delim(']') {
			return nil, errors.New("unterminated JSON array")
		}
		return arr, nil
	default:
		return nil, fmt.Errorf("unexpected JSON delimiter %q", delim)
	}
}

func encodeOrderedJSON(buf *bytes.Buffer, value any) error {
	return encodeOrderedValue(buf, value, "")
}

func encodeOrderedValue(buf *bytes.Buffer, value any, indent string) error {
	switch v := value.(type) {
	case *orderedObject:
		if len(v.Fields) == 0 {
			buf.WriteString("{}")
			return nil
		}
		buf.WriteString("{\n")
		childIndent := indent + "  "
		for i, field := range v.Fields {
			buf.WriteString(childIndent)
			key, err := json.Marshal(field.Key)
			if err != nil {
				return err
			}
			buf.Write(key)
			buf.WriteString(": ")
			if err := encodeOrderedValue(buf, field.Value, childIndent); err != nil {
				return err
			}
			if i < len(v.Fields)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent)
		buf.WriteByte('}')
		return nil
	case orderedArray:
		if len(v) == 0 {
			buf.WriteString("[]")
			return nil
		}
		buf.WriteString("[\n")
		childIndent := indent + "  "
		for i, item := range v {
			buf.WriteString(childIndent)
			if err := encodeOrderedValue(buf, item, childIndent); err != nil {
				return err
			}
			if i < len(v)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent)
		buf.WriteByte(']')
		return nil
	case string:
		encoded, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf.Write(encoded)
		return nil
	case json.Number:
		buf.WriteString(v.String())
		return nil
	case bool:
		buf.WriteString(strconv.FormatBool(v))
		return nil
	case nil:
		buf.WriteString("null")
		return nil
	default:
		return fmt.Errorf("unsupported JSON value %T", value)
	}
}
