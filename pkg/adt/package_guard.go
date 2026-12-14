package adt

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"strings"
)

// checkSafety checks if an operation is allowed by the safety configuration.
func (c *Client) checkSafety(op OperationType, opName string) error {
	return c.config.Safety.CheckOperation(op, opName)
}

// checkPackageSafety checks if operations on a package are allowed.
func (c *Client) checkPackageSafety(pkg string) error {
	return c.config.Safety.CheckPackage(pkg)
}

// checkObjectPackageSafety resolves the package for an existing object and
// validates it against the configured package whitelist. inLockSession sends
// the lookup in the session of the lock the calling write already holds (see
// getObjectPackage).
func (c *Client) checkObjectPackageSafety(ctx context.Context, objectURL string, inLockSession bool) error {
	if err := validateGatedObjectURL(objectURL); err != nil {
		return err
	}
	if len(c.config.Safety.AllowedPackages) == 0 {
		return nil
	}

	pkg, err := c.getObjectPackage(ctx, objectURL, inLockSession)
	if err != nil {
		return fmt.Errorf("resolving package for %s: %w", normalizeObjectURLForPackageCheck(objectURL), err)
	}

	return c.checkPackageSafety(pkg)
}

// CheckObjectPackageByName checks the package an existing object is in
// against the configured package whitelist, for a caller that knows the
// object by its TADIR type and name rather than by an ADT URL (MoveObject,
// which reassigns the package through ZADT_VSP). It resolves the package the
// way checkObjectPackageSafety does, through the repository search, and fails
// closed when no hit of that type and name carries a package. Without a
// whitelist it does nothing and sends nothing.
func (c *Client) CheckObjectPackageByName(ctx context.Context, objectType, name string) error {
	if len(c.config.Safety.AllowedPackages) == 0 {
		return nil
	}
	objectType = strings.ToUpper(strings.TrimSpace(objectType))
	name = strings.ToUpper(strings.TrimSpace(name))
	results, err := c.SearchObjectByType(ctx, name, objectType, 50)
	if err != nil {
		return fmt.Errorf("resolving package for %s %s: %w", objectType, name, err)
	}
	for _, r := range results {
		kind, _, _ := strings.Cut(strings.ToUpper(r.Type), "/")
		if strings.EqualFold(r.Name, name) && kind == objectType && r.PackageName != "" {
			return c.checkPackageSafety(r.PackageName)
		}
	}
	// The repository search knows only what ADT models. Smart Forms (SSFO),
	// SAPscript forms (FORM) and other objects ADT has no editor for are in
	// TADIR all the same, with their package: read it there.
	pkg, terr := c.tadirPackage(ctx, objectType, name)
	if terr != nil {
		return fmt.Errorf("resolving package for %s %s: package metadata not found (TADIR: %v)", objectType, name, terr)
	}
	if pkg == "" {
		return fmt.Errorf("resolving package for %s %s: package metadata not found", objectType, name)
	}
	return c.checkPackageSafety(pkg)
}

// tadirPackage is the package TADIR records for R3TR objectType name, or ""
// when TADIR has no entry. It is the package check's own fixed lookup -- one
// key, nothing from the caller but a quoted name -- so it does not go through
// the freestyle-SQL gate, any more than the repository search does: refusing
// it would only turn a verifiable object into an unverifiable one.
func (c *Client) tadirPackage(ctx context.Context, objectType, name string) (string, error) {
	for _, r := range objectType {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return "", fmt.Errorf("object type %q", objectType)
		}
	}
	res, err := c.runQueryRaw(ctx, fmt.Sprintf(
		"SELECT devclass FROM tadir WHERE pgmid = 'R3TR' AND object = '%s' AND obj_name = '%s'",
		objectType, sqlQuote(name)), 1)
	if err != nil {
		return "", err
	}
	if res == nil || len(res.Rows) == 0 {
		return "", nil
	}
	return strings.TrimSpace(cell(res.Rows[0], "DEVCLASS")), nil
}

// TADIRPackage is the package TADIR records for R3TR objectType name, or ""
// when there is no entry, read the way the package guard reads it (not
// through the freestyle-SQL gate).
func (c *Client) TADIRPackage(ctx context.Context, objectType, name string) (string, error) {
	return c.tadirPackage(ctx, objectType, name)
}

// checkTransportableEdit checks if editing objects that require transports is allowed.
func (c *Client) checkTransportableEdit(transport, opName string) error {
	return c.config.Safety.CheckTransportableEdit(transport, opName)
}

func (c *Client) getObjectPackage(ctx context.Context, objectURL string, inLockSession bool) (string, error) {
	normalized := normalizeObjectURLForPackageCheck(objectURL)
	objectName, err := objectNameFromURL(normalized)
	if err != nil {
		return "", err
	}

	// inLockSession is set when the write that runs this lookup carries a
	// caller-supplied lock handle (MutationContext.LockHandle): its gate then
	// runs after the LOCK, and the lookup is sent stateful so it joins that
	// lock's context instead of relying on stateless-request isolation to leave
	// the context alone. It follows the handle, not the age of any lock record,
	// so neither a long-held lock nor a stale unrelated record changes it.
	results, err := c.searchObjectByType(ctx, objectName, "", 20, inLockSession)
	if err != nil {
		return "", err
	}

	canonicalURL := canonicalizeObjectURL(normalized)
	for _, result := range results {
		if result.PackageName == "" {
			continue
		}
		if canonicalizeObjectURL(result.URI) == canonicalURL {
			return result.PackageName, nil
		}
	}

	// Some releases return no package in the quick search, while the object's
	// metadata document always names it.
	body, _, err := c.readMetadata(ctx, normalized, inLockSession)
	if err != nil {
		return "", fmt.Errorf("package metadata not found: %w", err)
	}
	if pkg := packageRefOf([]byte(body)); pkg != "" {
		return pkg, nil
	}
	return "", fmt.Errorf("package metadata not found")
}

// adtCoreNS is the namespace of the packageRef an object metadata document
// names its package with.
const adtCoreNS = "http://www.sap.com/adt/core"

// packageRefOf returns the upper-cased package name from the adtcore
// packageRef that is a direct child of the root element of an object metadata
// document. The whole document is read first: it returns an empty string, and
// the gate refuses, unless the document parses to its end with one root
// element and exactly one such packageRef carrying a non-empty adtcore:name.
// Nested packageRef elements and those of other namespaces are ignored.
func packageRefOf(body []byte) string {
	decoder := xml.NewDecoder(bytes.NewReader(body))
	depth, roots, refs := 0, 0, 0
	pkg := ""
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ""
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 {
				roots++
			}
			if depth == 2 && t.Name.Space == adtCoreNS && t.Name.Local == "packageRef" {
				refs++
				names := 0
				for _, attr := range t.Attr {
					if attr.Name.Space == adtCoreNS && attr.Name.Local == "name" {
						names++
						pkg = strings.ToUpper(strings.TrimSpace(attr.Value))
					}
				}
				if names != 1 {
					return ""
				}
			}
		case xml.EndElement:
			depth--
		}
	}
	if depth != 0 || roots != 1 || refs != 1 {
		return ""
	}
	return pkg
}

// validateGatedObjectURL refuses an object URL whose path the package check
// could judge differently from the server. The check resolves the package of
// what the URL names after normalizing it (a class include collapses to its
// class), while the raw URL is what is sent; a dot segment such as
// /oo/classes/zcl_ok/includes/%2e%2e/%2e%2e/%2e%2e/programs/programs/zprod
// would be judged as ZCL_OK and resolved by the server as ZPROD. Refused,
// before anything is sent:
//   - a "." or ".." path segment, literal or percent-encoded;
//   - a backslash, a control character, or any of "<>&;
//   - any percent escape other than %2f / %2F (namespaces, /DMO/ -> %2fdmo%2f).
func validateGatedObjectURL(objectURL string) error {
	refuse := func(why string) error {
		return fmt.Errorf("object URL %q refused by the package gate: %s", objectURL, why)
	}
	for i := 0; i < len(objectURL); i++ {
		ch := objectURL[i]
		switch {
		case ch < 0x20 || ch == 0x7f:
			return refuse("it contains a control character")
		case ch == '\\':
			return refuse("it contains a backslash")
		case ch == '"' || ch == '<' || ch == '>' || ch == '&':
			return refuse(fmt.Sprintf("it contains %q", ch))
		case ch == '%':
			// %2f keeps a namespace in one segment; %24 is the "$" of a
			// local package, as ADT search returns it (/packages/%24zdemo).
			// Neither decodes to anything a path can be bent with.
			if i+2 >= len(objectURL) || !allowedObjectURLEscape(objectURL[i+1:i+3]) {
				return refuse("the only percent escapes allowed are %2f and %24")
			}
		}
	}
	path := objectURL
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	// %2f is the only escape left, so decoding it is all the decoding there
	// is; a segment hidden behind it (zcl_ok%2f..) is a segment too.
	decoded := strings.ReplaceAll(strings.ReplaceAll(path, "%2f", "/"), "%2F", "/")
	for _, seg := range strings.Split(decoded, "/") {
		if seg == "." || seg == ".." {
			return refuse("it contains a dot segment")
		}
	}
	return nil
}

func allowedObjectURLEscape(hex string) bool {
	switch strings.ToLower(hex) {
	case "2f", "24":
		return true
	}
	return false
}

func normalizeObjectURLForPackageCheck(objectURL string) string {
	normalized := strings.TrimSuffix(objectURL, "/")

	if strings.HasSuffix(normalized, "/source/main") {
		normalized = strings.TrimSuffix(normalized, "/source/main")
	}

	// Strip /includes/... only for class sub-resources (e.g. /oo/classes/ZCL_FOO/includes/locals_def).
	// Program includes use /programs/includes/NAME where /includes/ is the collection path — don't strip.
	if idx := strings.Index(normalized, "/includes/"); idx >= 0 {
		prefix := normalized[:idx]
		if !strings.HasSuffix(prefix, "/programs") {
			return prefix
		}
	}

	return normalized
}

func canonicalizeObjectURL(objectURL string) string {
	normalized := normalizeObjectURLForPackageCheck(objectURL)
	if decoded, err := url.PathUnescape(normalized); err == nil {
		normalized = decoded
	}
	return strings.ToLower(strings.TrimSuffix(normalized, "/"))
}

func objectNameFromURL(objectURL string) (string, error) {
	normalized := normalizeObjectURLForPackageCheck(objectURL)
	parts := strings.Split(strings.Trim(normalized, "/"), "/")
	if len(parts) == 0 {
		return "", fmt.Errorf("invalid object URL")
	}

	name, err := url.PathUnescape(parts[len(parts)-1])
	if err != nil {
		return "", fmt.Errorf("decoding object name: %w", err)
	}
	if name == "" {
		return "", fmt.Errorf("invalid object URL")
	}

	return strings.ToUpper(name), nil
}

// AllowPackageTemporarily adds a package to the allowed list for the duration of
// an install/bootstrap operation. Returns a cleanup function that removes it.
// This is used by install tools (InstallZADTVSP, InstallAbapGit) which are
// self-contained bootstrap operations that should not be blocked by
// SAP_ALLOWED_PACKAGES restrictions.
func (c *Client) AllowPackageTemporarily(pkg string) func() {
	// If no package restrictions are configured, nothing to do
	if len(c.config.Safety.AllowedPackages) == 0 {
		return func() {}
	}

	// If already allowed, nothing to do
	if c.config.Safety.IsPackageAllowed(pkg) {
		return func() {}
	}

	// Add to allowed packages
	c.config.Safety.AllowedPackages = append(c.config.Safety.AllowedPackages, pkg)

	// Return cleanup function
	return func() {
		// Remove the temporarily added package
		for i, p := range c.config.Safety.AllowedPackages {
			if strings.EqualFold(p, pkg) {
				c.config.Safety.AllowedPackages = append(
					c.config.Safety.AllowedPackages[:i],
					c.config.Safety.AllowedPackages[i+1:]...,
				)
				return
			}
		}
	}
}
