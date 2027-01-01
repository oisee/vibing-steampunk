package adt

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// SAP's RAP generators build a service stack (CDS views, behavior, service
// definition and binding) from one database table.
const (
	rapGeneratorPath    = "/sap/bc/adt/businessservices/generators/"
	rapGeneratorContent = "application/vnd.sap.adt.repository.generator.content.v1+json"
	rapGeneratorSchema  = "application/vnd.sap.adt.repository.generator.schema.v1+json"
	rapGeneratorPreview = "application/vnd.sap.adt.repository.generator.preview.v1+xml"
	rapGeneratorRun     = "application/vnd.sap.adt.repository.generator.v1+json"
)

// RAPGeneratorOptions names the generator and what it works on.
type RAPGeneratorOptions struct {
	Generator string // uiservice (default) or webapiservice
	Table     string
	Package   string
	Transport string
	// Content holds only the values to change in SAP's proposal.
	Content map[string]any
}

// RAPGeneratorMessage is the generator's validation answer.
type RAPGeneratorMessage struct {
	Severity string `xml:"SEVERITY" json:"severity"`
	Text     string `xml:"SHORT_TEXT" json:"text,omitempty"`
	LongText string `xml:"LONG_TEXT" json:"longText,omitempty"`
}

// RAPGeneratorObject is one object the generator plans or created.
type RAPGeneratorObject struct {
	URI         string `xml:"uri,attr" json:"uri"`
	Type        string `xml:"type,attr" json:"type"`
	Name        string `xml:"name,attr" json:"name"`
	Description string `xml:"description,attr" json:"description,omitempty"`
}

// RAPGeneratorResult is the answer of a run. SAP confirms only the service
// binding, so the planned objects are returned as well.
type RAPGeneratorResult struct {
	Planned   []RAPGeneratorObject `json:"planned"`
	Confirmed []RAPGeneratorObject `json:"confirmed"`
}

func (o *RAPGeneratorOptions) normalize() error {
	o.Table = strings.ToUpper(strings.TrimSpace(o.Table))
	o.Package = strings.ToUpper(strings.TrimSpace(o.Package))
	o.Transport = strings.ToUpper(strings.TrimSpace(o.Transport))
	if o.Generator == "" {
		o.Generator = "uiservice"
	}
	if o.Generator != "uiservice" && o.Generator != "webapiservice" {
		return fmt.Errorf("unknown generator %q: use uiservice or webapiservice", o.Generator)
	}
	if o.Table == "" || o.Package == "" {
		return fmt.Errorf("table and package are required")
	}
	return nil
}

func (c *Client) rapGeneratorRequest(ctx context.Context, o RAPGeneratorOptions, part, accept string, query url.Values, body []byte) ([]byte, error) {
	query.Set("referencedObject", "/sap/bc/adt/ddic/tables/"+url.PathEscape(strings.ToLower(o.Table)))
	req := &RequestOptions{Method: http.MethodGet, Query: query, Accept: accept}
	if body != nil {
		req.Method, req.Body, req.ContentType = http.MethodPost, body, rapGeneratorContent
	}
	resp, err := c.transport.Request(ctx, rapGeneratorPath+o.Generator+part, req)
	if err != nil {
		return nil, fmt.Errorf("RAP generator %s%s: %w", o.Generator, part, err)
	}
	return resp.Body, nil
}

// RAPGeneratorSchema returns the JSON schema of the generator input.
func (c *Client) RAPGeneratorSchema(ctx context.Context, o RAPGeneratorOptions) (json.RawMessage, error) {
	if err := c.checkSafety(OpRead, "RAPGeneratorSchema"); err != nil {
		return nil, err
	}
	if err := o.normalize(); err != nil {
		return nil, err
	}
	body, err := c.rapGeneratorRequest(ctx, o, "/schema", rapGeneratorSchema, url.Values{"package": {o.Package}}, nil)
	if err == nil && !json.Valid(body) {
		err = fmt.Errorf("RAP generator schema is not JSON")
	}
	return body, err
}

// RAPGeneratorContent returns SAP's proposed input with o.Content merged in.
func (c *Client) RAPGeneratorContent(ctx context.Context, o RAPGeneratorOptions) (json.RawMessage, error) {
	if err := c.checkSafety(OpRead, "RAPGeneratorContent"); err != nil {
		return nil, err
	}
	if err := o.normalize(); err != nil {
		return nil, err
	}
	proposal, err := c.rapGeneratorRequest(ctx, o, "/content", rapGeneratorContent, url.Values{"package": {o.Package}}, nil)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{"metadata", "general.referenceObjectName"} {
		if hasPath(o.Content, key) {
			return nil, fmt.Errorf("content key %q is set from the table and the package", key)
		}
	}
	metadata, err := json.Marshal(struct {
		Package        string `json:"package"`
		MasterLanguage string `json:"masterLanguage"`
	}{o.Package, c.config.Language})
	if err != nil {
		return nil, err
	}
	changes := map[string]any{"metadata": json.RawMessage(metadata)}
	for k, v := range o.Content {
		changes[k] = v
	}
	return mergeInOrder(proposal, changes, "")
}

func hasPath(m map[string]any, path string) bool {
	key, rest, nested := strings.Cut(path, ".")
	v, ok := m[key]
	if !ok || !nested {
		return ok
	}
	sub, _ := v.(map[string]any)
	return hasPath(sub, rest)
}

// mergeInOrder replaces values of a JSON object and keeps its key order,
// because SAP's parser refuses another order. Unknown keys are an error.
func mergeInOrder(object json.RawMessage, changes map[string]any, path string) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(object))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, fmt.Errorf("RAP generator content %q is not a JSON object", path)
	}
	seen := map[string]bool{}
	var members []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("RAP generator content: %w", err)
		}
		key, _ := tok.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, fmt.Errorf("RAP generator content: %w", err)
		}
		seen[key] = true
		if change, ok := changes[key]; ok {
			if sub, isObject := change.(map[string]any); isObject {
				value, err = mergeInOrder(value, sub, path+key+".")
			} else if _, raw := change.(json.RawMessage); !raw && value[0] == '{' {
				err = fmt.Errorf("content key %q must be an object", path+key)
			} else {
				value, err = json.Marshal(change)
			}
			if err != nil {
				return nil, err
			}
		}
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		members = append(members, string(name)+":"+string(value))
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("RAP generator content: %w", err)
	}
	for key := range changes {
		if !seen[key] {
			return nil, fmt.Errorf("content key %q is not in SAP's proposal", path+key)
		}
	}
	return json.RawMessage("{" + strings.Join(members, ",") + "}"), nil
}

// RAPGeneratorValidate checks the input: package, names, authorization.
func (c *Client) RAPGeneratorValidate(ctx context.Context, o RAPGeneratorOptions) (*RAPGeneratorMessage, error) {
	content, err := c.RAPGeneratorContent(ctx, o)
	if err != nil {
		return nil, err
	}
	_ = o.normalize() // passed in RAPGeneratorContent
	return c.rapGeneratorValidate(ctx, o, content)
}

func (c *Client) rapGeneratorValidate(ctx context.Context, o RAPGeneratorOptions, content []byte) (*RAPGeneratorMessage, error) {
	body, err := c.rapGeneratorRequest(ctx, o, "/validation", "application/vnd.sap.as+xml;charset=utf-8;dataname=com.sap.adt.StatusMessage",
		url.Values{"package": {o.Package}, "checks": {"package,referencedobject,authorization"}}, content)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Message RAPGeneratorMessage `xml:"values>DATA"`
	}
	if err := xml.Unmarshal(body, &answer); err != nil {
		return nil, fmt.Errorf("parsing RAP generator validation: %w", err)
	}
	if answer.Message.Severity == "" {
		return nil, fmt.Errorf("RAP generator validation has no severity")
	}
	return &answer.Message, nil
}

// RAPGeneratorPreview lists the objects a run would create.
func (c *Client) RAPGeneratorPreview(ctx context.Context, o RAPGeneratorOptions) ([]RAPGeneratorObject, error) {
	content, err := c.RAPGeneratorContent(ctx, o)
	if err != nil {
		return nil, err
	}
	_ = o.normalize() // passed in RAPGeneratorContent
	return c.rapGeneratorPreview(ctx, o, content)
}

func (c *Client) rapGeneratorPreview(ctx context.Context, o RAPGeneratorOptions, content []byte) ([]RAPGeneratorObject, error) {
	body, err := c.rapGeneratorRequest(ctx, o, "/preview", rapGeneratorPreview, url.Values{}, content)
	if err != nil {
		return nil, err
	}
	return parseRAPGeneratorObjects(body)
}

func parseRAPGeneratorObjects(body []byte) ([]RAPGeneratorObject, error) {
	var refs struct {
		Objects []RAPGeneratorObject `xml:"objectReference"`
	}
	if err := xml.Unmarshal(body, &refs); err != nil {
		return nil, fmt.Errorf("parsing RAP generator objects: %w", err)
	}
	return refs.Objects, nil
}

// GenerateRAPService creates the service stack after SAP's validation and
// preview have passed.
func (c *Client) GenerateRAPService(ctx context.Context, o RAPGeneratorOptions) (*RAPGeneratorResult, error) {
	if err := c.checkSafety(OpCreate, "GenerateRAPService"); err != nil {
		return nil, err
	}
	if err := o.normalize(); err != nil {
		return nil, err
	}
	if err := c.checkMutation(ctx, MutationContext{Op: OpCreate, OpName: "GenerateRAPService", Package: o.Package, Transport: o.Transport}); err != nil {
		return nil, err
	}
	// Without a request SAP may pick any open one of the user.
	if o.Transport == "" && !strings.HasPrefix(o.Package, "$") {
		return nil, fmt.Errorf("package %s needs a transport request", o.Package)
	}
	// SAP's validation accepts a missing package and a missing table.
	if exists, err := c.PackageExists(ctx, o.Package); err != nil {
		return nil, fmt.Errorf("checking package %s: %w", o.Package, err)
	} else if !exists {
		return nil, fmt.Errorf("package %s does not exist", o.Package)
	}
	if _, err := c.GetTable(ctx, o.Table); err != nil {
		return nil, fmt.Errorf("checking table %s: %w", o.Table, err)
	}
	content, err := c.RAPGeneratorContent(ctx, o)
	if err != nil {
		return nil, err
	}
	message, err := c.rapGeneratorValidate(ctx, o, content)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(message.Severity, "OK") {
		return nil, fmt.Errorf("SAP refused the input (%s): %s %s; nothing was generated", message.Severity, message.Text, message.LongText)
	}
	planned, err := c.rapGeneratorPreview(ctx, o, content)
	if err != nil {
		return nil, err
	}
	if len(planned) == 0 {
		return nil, fmt.Errorf("the preview lists no objects; nothing was generated")
	}
	for _, object := range planned {
		if object.Description != "CREATE" {
			return nil, fmt.Errorf("the preview plans %q for %s %s, not CREATE; nothing was generated", object.Description, object.Type, object.Name)
		}
	}
	body, err := c.rapGeneratorRequest(ctx, o, "", rapGeneratorRun, url.Values{"corrNr": {o.Transport}}, content)
	if err != nil {
		return nil, fmt.Errorf("%w; SAP may have created some objects, check package %s before a retry", err, o.Package)
	}
	confirmed, err := parseRAPGeneratorObjects(body)
	if err != nil {
		return nil, fmt.Errorf("%w; the run was sent, check package %s", err, o.Package)
	}
	return &RAPGeneratorResult{Planned: planned, Confirmed: confirmed}, nil
}
