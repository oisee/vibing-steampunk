package adt

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// --- ABAP Dynamic Logpoints (ADT /dlp resources, SAP package SDLP_ADT) ---
//
// Dynamic logpoints are user-scoped, auto-expiring runtime artifacts: they log
// field values at a source position without changing the code and without a
// transport. The server side is CL_DLP_ADT_RES_* and is gated by CL_DLP_AUTHORITY,
// so a user without DLP authorization sees the whole /dlp tree disappear from
// the ADT discovery document (403/404 on the endpoints below).

const (
	// logpointsPath is the DLP collection resource.
	logpointsPath = "/sap/bc/adt/dlp/logpoints"
	// logpointLocationInfoPath checks whether a source position accepts a logpoint.
	logpointLocationInfoPath = "/sap/bc/adt/dlp/locationinfo"
	// logpointLogServersPath transfers recorded logs from the per-server kernel
	// RTM buffer into the database, which is what makes them readable at all.
	logpointLogServersPath = "/sap/bc/adt/dlp/logs/servers"

	// Content types served/accepted by the DLP resources.
	ctLogpoint         = "application/vnd.sap.adt.dlp.logpoint+xml"
	ctLogpointListFull = "application/vnd.sap.adt.dlp.logpointlistfull+xml"
	ctLogpointList     = "application/vnd.sap.adt.dlp.logpointlist+xml"
	ctLogKeys          = "application/vnd.sap.adt.dlp.logkeys+xml"
	ctLogFields        = "application/vnd.sap.adt.dlp.logfields+xml"
	ctLocationCheck    = "application/vnd.sap.adt.dlp.locationcheck+xml"
	ctLogServers       = "application/vnd.sap.adt.dlp.logservers+xml"

	// Logpoint activation states (IF_DLP_DYNAMIC_LOGPOINT=>C_STATUS_*).
	LogpointStateActive             = "A"
	LogpointStateNotYetActivated    = "N"
	LogpointStateDeactivated        = "D"
	LogpointStateOtherVersionActive = "O"

	// Logpoint usage types (IF_DLP_DYNAMIC_LOGPOINT=>C_USAGE_TYPE_*).
	LogpointUsageTypeDefault  = "D"
	LogpointUsageTypeSQLTrace = "S"

	// logpointDefaultActiveHours is the activation window used when the caller
	// does not pass one. The server rejects an initial deactivation time
	// ("Deactivation time 0 is in the past"), so a window is always sent.
	logpointDefaultActiveHours = 8
)

// LogpointID is the four-part key of a dynamic logpoint. It matches the ADT URI
// template /sap/bc/adt/dlp/logpoints/{program}/{include}/{line}/{groupId}.
type LogpointID struct {
	Program string `json:"program"`
	Include string `json:"include"`
	Line    int    `json:"line"`
	GroupID string `json:"groupId"`
}

// Path renders the logpoint's ADT resource path with all segments URL-escaped.
// Group IDs start with '%' (e.g. "%_AAGCSAULCQP5DKN4UYT7XVLBEU"), so escaping
// is mandatory.
func (id LogpointID) Path() string {
	return fmt.Sprintf("%s/%s/%s/%d/%s",
		logpointsPath,
		url.PathEscape(id.Program),
		url.PathEscape(id.Include),
		id.Line,
		url.PathEscape(id.GroupID),
	)
}

// String renders the logpoint key in a compact human-readable form.
func (id LogpointID) String() string {
	return fmt.Sprintf("%s/%s:%d [%s]", id.Program, id.Include, id.Line, id.GroupID)
}

// IsComplete reports whether all four key parts are set.
func (id LogpointID) IsComplete() bool {
	return id.Program != "" && id.Include != "" && id.Line > 0 && id.GroupID != ""
}

// Logpoint is one dynamic logpoint as reported by the DLP resources.
type Logpoint struct {
	LogpointID

	// URI is the logpoint's own ADT resource URI (already URL-escaped) and can
	// be fed back into GetLogpointLogKeys / DeleteLogpoint.
	URI string `json:"uri,omitempty"`
	// SourceURI is the ADT source URI of the logged include, with #start=<line>.
	SourceURI string `json:"sourceUri,omitempty"`
	// MainProgramURI is the ADT URI of the main program of the include.
	MainProgramURI string `json:"mainProgramUri,omitempty"`

	// Definition
	Description     string `json:"description,omitempty"`
	Fields          string `json:"fields,omitempty"`
	Condition       string `json:"condition,omitempty"`
	SubKey          string `json:"subKey,omitempty"`
	UsageType       string `json:"usageType,omitempty"`
	RollareaCounter string `json:"rollareaCounter,omitempty"`
	CreatedBy       string `json:"createdBy,omitempty"`
	ChangedBy       string `json:"changedBy,omitempty"`
	ChangedAt       string `json:"changedAt,omitempty"`
	ExpiresAt       string `json:"expiresAt,omitempty"`

	// Activation
	State       string   `json:"state,omitempty"`
	ActivatedBy string   `json:"activatedBy,omitempty"`
	ActiveSince string   `json:"activeSince,omitempty"`
	ActiveUntil string   `json:"activeUntil,omitempty"`
	Users       []string `json:"users,omitempty"`
	Servers     []string `json:"servers,omitempty"`

	// Summary (present in list responses only)
	ShortInfo  string `json:"shortInfo,omitempty"`
	Executions int    `json:"executions"`
	LastCall   string `json:"lastCall,omitempty"`
	ETag       string `json:"eTag,omitempty"`
}

// ListLogpointsOptions filters the dynamic logpoint list.
type ListLogpointsOptions struct {
	// SourceURI restricts the list to one include. When empty the full list of
	// logpoints visible to the user is returned.
	SourceURI string
	// ObjectType/ObjectName/Include/Parent are a convenience alternative to
	// SourceURI (resolved via ResolveLogpointSourceURI).
	ObjectType string
	ObjectName string
	Include    string
	Parent     string
	// User restricts the list to one owner. Empty = all owners.
	User string
	// UsageType is "D" (default) or "S" (SQL trace). Empty = "D".
	UsageType string
	// ForceRTMUpdate asks the server to flush runtime measurement data first.
	ForceRTMUpdate bool
}

// CreateLogpointOptions describes a logpoint to create.
type CreateLogpointOptions struct {
	// SourceURI is the ADT source URI of the position, e.g.
	// "/sap/bc/adt/programs/programs/ZTEST/source/main#start=42".
	// The #start=<line> fragment carries the line number.
	SourceURI string
	// ObjectType/ObjectName/Include/Parent/Line are a convenience alternative
	// to SourceURI (resolved via ResolveLogpointSourceURI).
	ObjectType string
	ObjectName string
	Include    string
	Parent     string
	Line       int

	// Fields is the space-separated list of ABAP expressions to log, e.g.
	// "SY-UNAME LS_ORDER-VBELN LINES( LT_ITEMS )".
	Fields string
	// Condition is an optional ABAP condition; the logpoint only fires when it
	// evaluates to true, e.g. "SY-UNAME = 'DEVELOPER'".
	Condition string
	// SubKey groups log entries under a caller-defined key.
	SubKey string
	// Description is the short text shown in the logpoint list.
	Description string
	// ActivityType maps to USAGE_SPECIFIC_ATTRIBUTE1 (single character).
	ActivityType string
	// RollareaCounter limits the number of internal sessions that log.
	RollareaCounter string
	// RetentionTimeInDays keeps recorded results for that many days.
	RetentionTimeInDays int
	// ActiveUntil is the end of the activation window (UTC). When zero,
	// logpointDefaultActiveHours from now is used; the server rejects an empty
	// deactivation time.
	ActiveUntil time.Time
	// Users restricts logging to these users ("*" = all users, the server default).
	Users []string
	// Servers restricts logging to these application servers.
	Servers []string
	// Inactive creates the logpoint without activating it.
	Inactive bool
}

// LogpointLogsOptions filters the recorded log keys of a logpoint.
type LogpointLogsOptions struct {
	// SkipCollect suppresses the log transfer that normally runs before
	// reading. Recorded hits live in the per-server kernel RTM buffer and only
	// become readable through logs/keys after they are transferred to the
	// database (otherwise you wait for RTM_PERIODIC_JOB, hourly by default).
	// The zero value therefore collects, which is the safe default.
	SkipCollect bool
	// CollectCurrentServerOnly limits that transfer to the current application
	// server. Faster, but hits recorded on other servers stay invisible.
	CollectCurrentServerOnly bool
	// MaxCount caps the number of subkeys returned (0 = server default).
	MaxCount int
	// SubKeyFilter is a covers-pattern filter on the subkey (SAP "CP" semantics).
	SubKeyFilter string
	// ForCurrentServerOnly restricts results to the current application server.
	ForCurrentServerOnly bool
	// IncludeFields additionally fetches the logged field values per subkey.
	IncludeFields bool
	// MaxEntries caps how many subkeys are expanded when IncludeFields is set
	// (0 = expand all returned subkeys).
	MaxEntries int
}

// LogpointLogKey is one recorded subkey of a logpoint.
type LogpointLogKey struct {
	// GeneratedAt is the generation timestamp of the program version the entry
	// belongs to. Log entries are versioned per generated program.
	GeneratedAt string `json:"generatedAt,omitempty"`
	Value       string `json:"value"`
	Calls       int    `json:"calls"`
	LastCall    string `json:"lastCall,omitempty"`
	// FieldsURI is the ADT URI of the logged field values for this subkey.
	FieldsURI string `json:"fieldsUri,omitempty"`
	// SQLTraceURI is set when the logpoint also recorded an SQL trace.
	SQLTraceURI string `json:"sqlTraceUri,omitempty"`
	// Fields holds the logged values when LogpointLogsOptions.IncludeFields is set.
	Fields []LogpointLogField `json:"fields,omitempty"`
}

// LogpointLogField is one logged field value of a log entry.
type LogpointLogField struct {
	Name string `json:"name"`
	// Kind is the component kind reported by the server:
	// E elementary, S structure, T internal table, C call stack.
	Kind string `json:"kind,omitempty"`
	// Value is the rendered value. Structures render as [a, b], tables as a
	// list of their rows.
	Value string `json:"value"`
	// Type is the one-character ABAP type of an elementary value
	// (I, C, N, P, D, T, X, F, g for string, ...).
	Type string `json:"type,omitempty"`
	// Truncated reports that the kernel cut the recorded value short.
	Truncated bool `json:"truncated,omitempty"`
}

// LogpointLogs is the result of GetLogpointLogs.
type LogpointLogs struct {
	LogpointID
	Keys []LogpointLogKey `json:"keys"`
	// Collected reports the log transfer that ran before reading, if any.
	Collected *LogpointCollectionSummary `json:"collected,omitempty"`
}

// LogpointCollectionSummary is the result of transferring recorded logs from
// the application servers' RTM buffers into the database.
type LogpointCollectionSummary struct {
	CollectedLogs int      `json:"collectedLogs"`
	Success       []string `json:"success,omitempty"`
	Unreached     []string `json:"unreached,omitempty"`
	// Failures lists servers whose transfer was reached but failed.
	Failures []LogpointCollectionFailure `json:"failures,omitempty"`
}

// LogpointCollectionFailure is one failed per-server log transfer.
type LogpointCollectionFailure struct {
	Server       string `json:"server"`
	ReturnCode   string `json:"returnCode,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
}

// LogpointLocationCheck is the result of CheckLogpointLocation.
type LogpointLocationCheck struct {
	Possible       bool   `json:"possible"`
	Message        string `json:"message,omitempty"`
	SourceURI      string `json:"sourceUri,omitempty"`
	MainProgramURI string `json:"mainProgramUri,omitempty"`
}

// ListLogpoints returns the dynamic logpoints visible to the current user.
// Without opts.SourceURI the full list is fetched; with it, only the logpoints
// of that include (abridged list — definition details are omitted by the server).
func (c *Client) ListLogpoints(ctx context.Context, opts *ListLogpointsOptions) ([]Logpoint, error) {
	if err := c.checkSafety(OpRead, "ListLogpoints"); err != nil {
		return nil, err
	}
	if opts == nil {
		opts = &ListLogpointsOptions{}
	}

	sourceURI, err := resolveLogpointSourceURIFromOptions(opts.SourceURI, opts.ObjectType, opts.ObjectName, opts.Include, opts.Parent, 0)
	if err != nil {
		return nil, err
	}

	query := url.Values{}
	accept := ctLogpointListFull
	if sourceURI != "" {
		// The abridged content type is the one registered for the adtUri template.
		accept = ctLogpointList
		query.Set("adtUri", sourceURI)
	}
	if opts.User != "" {
		query.Set("user", strings.ToUpper(opts.User))
	}
	if opts.UsageType != "" {
		query.Set("usageType", strings.ToUpper(opts.UsageType))
	}
	if opts.ForceRTMUpdate {
		query.Set("forceRtmUpdate", "true")
		// forceRtmUpdate alone does not surface recorded hits: they sit in the
		// per-server kernel RTM buffer until they are transferred to the
		// database. Do that first so the execution counters are current.
		if _, err := c.CollectLogpointLogs(ctx, false); err != nil {
			return nil, fmt.Errorf("transferring logpoint logs before listing: %w", err)
		}
	}

	resp, err := c.transport.Request(ctx, logpointsPath, &RequestOptions{
		Method: http.MethodGet,
		Accept: accept,
		Query:  query,
	})
	if err != nil {
		return nil, fmt.Errorf("listing logpoints: %w", describeLogpointError(err))
	}

	return ParseLogpointList(resp.Body)
}

// GetLogpoint reads a single dynamic logpoint by its key.
func (c *Client) GetLogpoint(ctx context.Context, id LogpointID) (*Logpoint, error) {
	if err := c.checkSafety(OpRead, "GetLogpoint"); err != nil {
		return nil, err
	}
	if !id.IsComplete() {
		return nil, fmt.Errorf("logpoint key is incomplete: program, include, line and groupId are all required")
	}

	resp, err := c.transport.Request(ctx, id.Path(), &RequestOptions{
		Method: http.MethodGet,
		Accept: ctLogpoint,
	})
	if err != nil {
		return nil, fmt.Errorf("reading logpoint %s: %w", id, describeLogpointError(err))
	}

	lp, err := ParseLogpoint(resp.Body)
	if err != nil {
		return nil, err
	}
	lp.LogpointID = id
	if lp.URI == "" {
		lp.URI = id.Path()
	}
	return lp, nil
}

// CreateLogpoint creates a dynamic logpoint and returns it as stored by the server.
func (c *Client) CreateLogpoint(ctx context.Context, opts *CreateLogpointOptions) (*Logpoint, error) {
	if err := c.checkSafety(OpCreate, "CreateLogpoint"); err != nil {
		return nil, err
	}
	if opts == nil {
		return nil, fmt.Errorf("options are required")
	}

	// The list-only fallback of the resolver builds #start=1 for an object
	// without a line; a logpoint must not silently land on line 1.
	if opts.SourceURI == "" && opts.ObjectName != "" && opts.Line <= 0 {
		return nil, fmt.Errorf("line must be a positive source line, got %d", opts.Line)
	}
	sourceURI, err := resolveLogpointSourceURIFromOptions(opts.SourceURI, opts.ObjectType, opts.ObjectName, opts.Include, opts.Parent, opts.Line)
	if err != nil {
		return nil, err
	}
	if sourceURI == "" {
		return nil, fmt.Errorf("source_uri (or object_type + object_name + line) is required")
	}
	if line, ok := logpointStartLine(sourceURI); !ok {
		return nil, fmt.Errorf("source URI %q carries no line: append #start=<line> or pass line", sourceURI)
	} else if line <= 0 {
		return nil, fmt.Errorf("source URI %q has line %d: the line must be positive", sourceURI, line)
	}

	body := BuildLogpointPayload(sourceURI, opts)

	resp, err := c.transport.Request(ctx, logpointsPath, &RequestOptions{
		Method:      http.MethodPost,
		ContentType: ctLogpoint,
		Accept:      ctLogpoint,
		Body:        []byte(body),
	})
	if err != nil {
		return nil, fmt.Errorf("creating logpoint at %s: %w", sourceURI, describeLogpointError(err))
	}

	// The server answers 201 with an empty body and the new resource in Location.
	id, err := ParseLogpointURI(resp.Headers.Get("Location"))
	if err != nil {
		return nil, fmt.Errorf("logpoint created but its location could not be parsed: %w", err)
	}

	// Read it back so the caller sees the effective definition and activation.
	lp, err := c.GetLogpoint(ctx, id)
	if err != nil {
		// Creation succeeded; report the identity even if the read-back failed.
		return &Logpoint{LogpointID: id, URI: id.Path(), SourceURI: sourceURI}, nil
	}
	return lp, nil
}

// DeleteLogpoint deletes a dynamic logpoint. When onlyData is true only the
// recorded results are reset and the logpoint itself is kept.
func (c *Client) DeleteLogpoint(ctx context.Context, id LogpointID, onlyData bool) error {
	if err := c.checkSafety(OpDelete, "DeleteLogpoint"); err != nil {
		return err
	}
	if !id.IsComplete() {
		return fmt.Errorf("logpoint key is incomplete: program, include, line and groupId are all required")
	}

	path := id.Path()
	if onlyData {
		// The optional {part} segment "logs" maps to delete( i_only_data = 'X' ).
		path += "/logs"
	}

	if _, err := c.transport.Request(ctx, path, &RequestOptions{
		Method: http.MethodDelete,
		Accept: "*/*",
	}); err != nil {
		return fmt.Errorf("deleting logpoint %s: %w", id, describeLogpointError(err))
	}
	return nil
}

// GetLogpointLogs fetches the recorded log keys of a logpoint and, when
// opts.IncludeFields is set, the logged field values per key.
func (c *Client) GetLogpointLogs(ctx context.Context, id LogpointID, opts *LogpointLogsOptions) (*LogpointLogs, error) {
	if err := c.checkSafety(OpRead, "GetLogpointLogs"); err != nil {
		return nil, err
	}
	if !id.IsComplete() {
		return nil, fmt.Errorf("logpoint key is incomplete: program, include, line and groupId are all required")
	}
	if opts == nil {
		opts = &LogpointLogsOptions{}
	}

	// Recorded hits are only readable once they have been moved out of the
	// per-server kernel RTM buffer into the database.
	var collected *LogpointCollectionSummary
	if !opts.SkipCollect {
		summary, err := c.CollectLogpointLogs(ctx, opts.CollectCurrentServerOnly)
		if err != nil {
			return nil, fmt.Errorf("transferring logpoint logs before reading: %w", err)
		}
		collected = summary
	}

	query := url.Values{}
	if opts.MaxCount > 0 {
		query.Set("maxCount", strconv.Itoa(opts.MaxCount))
	}
	if opts.SubKeyFilter != "" {
		query.Set("subKeyFilter", opts.SubKeyFilter)
	}
	if opts.ForCurrentServerOnly {
		query.Set("forCurrentServerOnly", "true")
	}

	resp, err := c.transport.Request(ctx, id.Path()+"/logs/keys", &RequestOptions{
		Method: http.MethodGet,
		Accept: ctLogKeys,
		Query:  query,
	})
	if err != nil {
		return nil, fmt.Errorf("reading log keys of logpoint %s: %w", id, describeLogpointError(err))
	}

	keys, err := ParseLogpointLogKeys(resp.Body)
	if err != nil {
		return nil, err
	}

	result := &LogpointLogs{LogpointID: id, Keys: keys, Collected: collected}
	if !opts.IncludeFields {
		return result, nil
	}

	limit := len(keys)
	if opts.MaxEntries > 0 && opts.MaxEntries < limit {
		limit = opts.MaxEntries
	}
	for i := 0; i < limit; i++ {
		if result.Keys[i].FieldsURI == "" {
			continue
		}
		fields, err := c.GetLogpointLogFields(ctx, result.Keys[i].FieldsURI)
		if err != nil {
			return result, fmt.Errorf("reading logged fields of subkey %q: %w", result.Keys[i].Value, err)
		}
		result.Keys[i].Fields = fields
	}
	return result, nil
}

// GetLogpointLogFields reads the logged field values of one log entry.
// fieldsURI comes from LogpointLogKey.FieldsURI.
func (c *Client) GetLogpointLogFields(ctx context.Context, fieldsURI string) ([]LogpointLogField, error) {
	if err := c.checkSafety(OpRead, "GetLogpointLogFields"); err != nil {
		return nil, err
	}
	if fieldsURI == "" {
		return nil, fmt.Errorf("fieldsURI is required")
	}

	resp, err := c.transport.Request(ctx, fieldsURI, &RequestOptions{
		Method: http.MethodGet,
		Accept: ctLogFields,
	})
	if err != nil {
		return nil, fmt.Errorf("reading logged fields: %w", describeLogpointError(err))
	}
	return ParseLogpointLogFields(resp.Body)
}

// CollectLogpointLogs transfers recorded logpoint hits from the application
// servers' kernel RTM buffers into the database. Without it, logs/keys stays
// empty until RTM_PERIODIC_JOB runs (hourly by default) — the execution
// counters and log entries simply are not in the database yet. This is the
// resource ADT itself registers as "Transfer logpoint logs to database"
// (CL_DLP_ADT_RES_LOG_SERVERS, POST /sap/bc/adt/dlp/logs/servers).
//
// currentServerOnly is faster but leaves hits recorded on other application
// servers invisible.
func (c *Client) CollectLogpointLogs(ctx context.Context, currentServerOnly bool) (*LogpointCollectionSummary, error) {
	// This only moves already-recorded data between kernel buffer and database,
	// so it is a read-side operation as far as the safety gate is concerned.
	if err := c.checkSafety(OpRead, "CollectLogpointLogs"); err != nil {
		return nil, err
	}

	query := url.Values{}
	if currentServerOnly {
		query.Set("forCurrentServerOnly", "true")
	}

	resp, err := c.transport.Request(ctx, logpointLogServersPath, &RequestOptions{
		Method: http.MethodPost,
		Accept: ctLogServers,
		Query:  query,
	})
	if err != nil {
		return nil, fmt.Errorf("transferring logpoint logs to the database: %w", describeLogpointError(err))
	}
	return ParseLogpointCollectionSummary(resp.Body)
}

// CheckLogpointLocation reports whether a source position accepts a logpoint.
func (c *Client) CheckLogpointLocation(ctx context.Context, sourceURI string) (*LogpointLocationCheck, error) {
	if err := c.checkSafety(OpRead, "CheckLogpointLocation"); err != nil {
		return nil, err
	}
	if sourceURI == "" {
		return nil, fmt.Errorf("sourceURI is required")
	}

	resp, err := c.transport.Request(ctx, logpointLocationInfoPath, &RequestOptions{
		Method: http.MethodGet,
		Accept: ctLocationCheck,
		Query:  url.Values{"adtUri": []string{sourceURI}},
	})
	if err != nil {
		return nil, fmt.Errorf("checking logpoint location %s: %w", sourceURI, describeLogpointError(err))
	}
	return ParseLogpointLocationCheck(resp.Body)
}

// --- Payload / URI construction ---

// BuildLogpointPayload renders the create payload for the DLP collection
// (Content-Type application/vnd.sap.adt.dlp.logpoint+xml, deserialized by ST
// SDLP_ADT_LOGPOINT into CL_DLP_ADT_RES_LOGPOINT=>TY_LOGPOINT).
func BuildLogpointPayload(sourceURI string, opts *CreateLogpointOptions) string {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	sb.WriteString(`<logpoints:logpoint xmlns:logpoints="http://www.sap.com/adt/categories/dynamiclogpoints"`)
	sb.WriteString(` xmlns:adtcore="http://www.sap.com/adt/core">`)

	fmt.Fprintf(&sb, `<location><includePosition adtcore:uri="%s"/></location>`, escapeXML(sourceURI))

	sb.WriteString(`<definition`)
	writeLogpointAttr(&sb, "description", opts.Description)
	writeLogpointAttr(&sb, "fields", opts.Fields)
	writeLogpointAttr(&sb, "condition", opts.Condition)
	writeLogpointAttr(&sb, "subKey", opts.SubKey)
	writeLogpointAttr(&sb, "activityType", opts.ActivityType)
	writeLogpointAttr(&sb, "rollareaCounter", opts.RollareaCounter)
	if opts.RetentionTimeInDays > 0 {
		fmt.Fprintf(&sb, ` retentionTimeInDays="%d"`, opts.RetentionTimeInDays)
	}
	fmt.Fprintf(&sb, ` usageType="%s"`, LogpointUsageTypeDefault)
	sb.WriteString(`/>`)

	if opts.Inactive {
		fmt.Fprintf(&sb, `<activation state="%s"/>`, LogpointStateNotYetActivated)
	} else {
		activeUntil := opts.ActiveUntil
		if activeUntil.IsZero() {
			activeUntil = time.Now().UTC().Add(logpointDefaultActiveHours * time.Hour)
		}
		fmt.Fprintf(&sb, `<activation state="%s" activeUntil="%s">`,
			LogpointStateActive, activeUntil.UTC().Format("2006-01-02T15:04:05Z"))
		writeLogpointNameList(&sb, "users", "user", opts.Users)
		writeLogpointNameList(&sb, "servers", "server", opts.Servers)
		sb.WriteString(`</activation>`)
	}

	sb.WriteString(`</logpoints:logpoint>`)
	return sb.String()
}

func writeLogpointAttr(sb *strings.Builder, name, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(sb, ` %s="%s"`, name, escapeXML(value))
}

func writeLogpointNameList(sb *strings.Builder, wrapper, item string, names []string) {
	if len(names) == 0 {
		return
	}
	fmt.Fprintf(sb, "<%s>", wrapper)
	for _, n := range names {
		fmt.Fprintf(sb, `<%s name="%s"/>`, item, escapeXML(n))
	}
	fmt.Fprintf(sb, "</%s>", wrapper)
}

// ResolveLogpointSourceURI builds the ADT source URI of a position from an
// object type, name and line. The #start=<line> fragment is what the DLP
// resources map back to program/include/line.
//
// Supported object types: PROG, CLAS, INTF, FUNC (needs parent), INCL, DDLS,
// BDEF, SRVD.
func ResolveLogpointSourceURI(objectType, name, include, parent string, line int) (string, error) {
	if name == "" {
		return "", fmt.Errorf("object name is required")
	}
	if line <= 0 {
		return "", fmt.Errorf("line must be positive")
	}

	encodedName := url.PathEscape(strings.ToUpper(name))
	var base string

	switch strings.ToUpper(objectType) {
	case "PROG", "":
		base = fmt.Sprintf("/sap/bc/adt/programs/programs/%s/source/main", encodedName)
	case "CLAS":
		// The DLP URI mapper resolves the class pool include and the
		// include-relative line itself, but it is picky about the URI shape
		// (both verified live): the main include must be addressed as the
		// plain class source — /includes/main/source/main is rejected — while a
		// class-local include takes /includes/{name} WITHOUT the /source/main
		// suffix, which is likewise rejected there.
		if include == "" || strings.EqualFold(include, "main") {
			base = fmt.Sprintf("/sap/bc/adt/oo/classes/%s/source/main", encodedName)
		} else {
			base = fmt.Sprintf("/sap/bc/adt/oo/classes/%s/includes/%s", encodedName, url.PathEscape(strings.ToLower(include)))
		}
	case "INTF":
		base = fmt.Sprintf("/sap/bc/adt/oo/interfaces/%s/source/main", encodedName)
	case "FUNC":
		if parent == "" {
			return "", fmt.Errorf("parent (function group name) is required for FUNC")
		}
		base = fmt.Sprintf("/sap/bc/adt/functions/groups/%s/fmodules/%s/source/main",
			url.PathEscape(strings.ToUpper(parent)), encodedName)
	case "INCL":
		base = fmt.Sprintf("/sap/bc/adt/programs/includes/%s/source/main", encodedName)
	case "DDLS":
		base = fmt.Sprintf("/sap/bc/adt/ddic/ddl/sources/%s/source/main", encodedName)
	case "BDEF":
		base = fmt.Sprintf("/sap/bc/adt/bo/behaviordefinitions/%s/source/main", encodedName)
	case "SRVD":
		base = fmt.Sprintf("/sap/bc/adt/ddic/srvd/sources/%s/source/main", encodedName)
	default:
		return "", fmt.Errorf("unsupported object type for logpoints: %s (supported: PROG, CLAS, INTF, FUNC, INCL, DDLS, BDEF, SRVD)", objectType)
	}

	return fmt.Sprintf("%s#start=%d", base, line), nil
}

// resolveLogpointSourceURIFromOptions returns sourceURI unchanged when set,
// otherwise derives it from the object coordinates. An empty result is not an
// error — ListLogpoints treats it as "no include filter".
func resolveLogpointSourceURIFromOptions(sourceURI, objectType, objectName, include, parent string, line int) (string, error) {
	if sourceURI != "" {
		if line > 0 && !strings.Contains(sourceURI, "#start=") {
			return fmt.Sprintf("%s#start=%d", sourceURI, line), nil
		}
		return sourceURI, nil
	}
	if objectName == "" {
		return "", nil
	}
	if line <= 0 {
		// Include-scoped list: no line needed, so build the plain source URI.
		return ResolveLogpointSourceURI(objectType, objectName, include, parent, 1)
	}
	return ResolveLogpointSourceURI(objectType, objectName, include, parent, line)
}

// logpointStartLine reads the line of the #start=<line>[,<column>] fragment
// of a source URI. ok is false when the URI carries no #start fragment.
func logpointStartLine(sourceURI string) (line int, ok bool) {
	idx := strings.Index(sourceURI, "#start=")
	if idx < 0 {
		return 0, false
	}
	v := sourceURI[idx+len("#start="):]
	if end := strings.IndexAny(v, ",;&"); end >= 0 {
		v = v[:end]
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, true
	}
	return n, true
}

// ParseLogpointURI splits an ADT logpoint URI into its key parts.
// Accepts both the escaped form returned by the server and a plain path.
func ParseLogpointURI(uri string) (LogpointID, error) {
	var id LogpointID
	if uri == "" {
		return id, fmt.Errorf("logpoint URI is empty")
	}

	// Strip everything up to and including the collection path.
	rest := uri
	if idx := strings.Index(rest, logpointsPath+"/"); idx >= 0 {
		rest = rest[idx+len(logpointsPath)+1:]
	} else if idx := strings.Index(rest, "/dlp/logpoints/"); idx >= 0 {
		rest = rest[idx+len("/dlp/logpoints/"):]
	}
	// Drop trailing sub-resources (/logs/keys, /logs/fields/..., /logs).
	if idx := strings.Index(rest, "/logs"); idx >= 0 {
		rest = rest[:idx]
	}
	rest = strings.Trim(rest, "/")

	parts := strings.Split(rest, "/")
	if len(parts) != 4 {
		return id, fmt.Errorf("unexpected logpoint URI %q: want .../{program}/{include}/{line}/{groupId}", uri)
	}

	program, err := url.PathUnescape(parts[0])
	if err != nil {
		return id, fmt.Errorf("decoding program in %q: %w", uri, err)
	}
	includeName, err := url.PathUnescape(parts[1])
	if err != nil {
		return id, fmt.Errorf("decoding include in %q: %w", uri, err)
	}
	line, err := strconv.Atoi(parts[2])
	if err != nil {
		return id, fmt.Errorf("decoding line in %q: %w", uri, err)
	}
	groupID, err := url.PathUnescape(parts[3])
	if err != nil {
		return id, fmt.Errorf("decoding group id in %q: %w", uri, err)
	}

	id = LogpointID{Program: program, Include: includeName, Line: line, GroupID: groupID}
	return id, nil
}

// --- XML parsing ---

// logpointXML mirrors the wire format of ST SDLP_ADT_LOGPOINT and the entries
// of SDLP_ADT_LOGPOINT_LIST. Element names are matched namespace-agnostically,
// following the convention of the other ADT parsers in this package.
type logpointXML struct {
	Location struct {
		IncludePosition struct {
			URI  string `xml:"uri,attr"`
			Type string `xml:"type,attr"`
			Name string `xml:"name,attr"`
		} `xml:"includePosition"`
		MainProgram struct {
			URI  string `xml:"uri,attr"`
			Name string `xml:"name,attr"`
		} `xml:"mainProgram"`
	} `xml:"location"`
	Summary struct {
		ShortInfo  string `xml:"shortInfo,attr"`
		Executions string `xml:"executions,attr"`
		LastCall   string `xml:"lastCall,attr"`
		ETag       string `xml:"eTag,attr"`
	} `xml:"summary"`
	Definition struct {
		Description         string `xml:"description,attr"`
		SubKey              string `xml:"subKey,attr"`
		Fields              string `xml:"fields,attr"`
		Condition           string `xml:"condition,attr"`
		RollareaCounter     string `xml:"rollareaCounter,attr"`
		RetentionTimeInDays string `xml:"retentionTimeInDays,attr"`
		ActivityType        string `xml:"activityType,attr"`
		UsageType           string `xml:"usageType,attr"`
		ChangedBy           string `xml:"changedBy,attr"`
		CreatedBy           string `xml:"createdBy,attr"`
		ChangedAt           string `xml:"changedAt,attr"`
		ExpiresAt           string `xml:"expiresAt,attr"`
	} `xml:"definition"`
	Activation struct {
		State         string `xml:"state,attr"`
		ActivatedBy   string `xml:"activatedBy,attr"`
		ActiveSince   string `xml:"activeSince,attr"`
		ActiveUntil   string `xml:"activeUntil,attr"`
		InactiveSince string `xml:"inactiveSince,attr"`
		InactivatedBy string `xml:"inactivatedBy,attr"`
		Users         struct {
			User []struct {
				Name string `xml:"name,attr"`
			} `xml:"user"`
		} `xml:"users"`
		Servers struct {
			Server []struct {
				Name string `xml:"name,attr"`
			} `xml:"server"`
		} `xml:"servers"`
	} `xml:"activation"`
	Links []struct {
		Href string `xml:"href,attr"`
		Rel  string `xml:"rel,attr"`
	} `xml:"link"`
}

type logpointListXML struct {
	Logpoints []logpointXML `xml:"logpoint"`
}

// ParseLogpointList parses a DLP logpoint list document (full or abridged).
func ParseLogpointList(data []byte) ([]Logpoint, error) {
	var doc logpointListXML
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing logpoint list: %w", err)
	}

	logpoints := make([]Logpoint, 0, len(doc.Logpoints))
	for i := range doc.Logpoints {
		logpoints = append(logpoints, *mapLogpoint(&doc.Logpoints[i]))
	}
	return logpoints, nil
}

// ParseLogpoint parses a single DLP logpoint document.
func ParseLogpoint(data []byte) (*Logpoint, error) {
	var doc logpointXML
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing logpoint: %w", err)
	}
	return mapLogpoint(&doc), nil
}

func mapLogpoint(x *logpointXML) *Logpoint {
	lp := &Logpoint{
		SourceURI:       x.Location.IncludePosition.URI,
		MainProgramURI:  x.Location.MainProgram.URI,
		ShortInfo:       x.Summary.ShortInfo,
		LastCall:        x.Summary.LastCall,
		ETag:            x.Summary.ETag,
		Description:     x.Definition.Description,
		Fields:          x.Definition.Fields,
		Condition:       x.Definition.Condition,
		SubKey:          x.Definition.SubKey,
		UsageType:       x.Definition.UsageType,
		RollareaCounter: x.Definition.RollareaCounter,
		CreatedBy:       x.Definition.CreatedBy,
		ChangedBy:       x.Definition.ChangedBy,
		ChangedAt:       x.Definition.ChangedAt,
		ExpiresAt:       x.Definition.ExpiresAt,
		State:           x.Activation.State,
		ActivatedBy:     x.Activation.ActivatedBy,
		ActiveSince:     x.Activation.ActiveSince,
		ActiveUntil:     x.Activation.ActiveUntil,
	}
	if x.Summary.Executions != "" {
		lp.Executions, _ = strconv.Atoi(strings.TrimSpace(x.Summary.Executions))
	}
	for _, u := range x.Activation.Users.User {
		lp.Users = append(lp.Users, u.Name)
	}
	for _, s := range x.Activation.Servers.Server {
		lp.Servers = append(lp.Servers, s.Name)
	}

	// The key lives in the self link; the location URIs only carry the source position.
	for _, link := range x.Links {
		if link.Rel != "self" {
			continue
		}
		lp.URI = link.Href
		if id, err := ParseLogpointURI(link.Href); err == nil {
			lp.LogpointID = id
		}
		break
	}
	if lp.Program == "" {
		// Single-logpoint documents carry no links; fall back to the include
		// name reported in the location ("<include> <mainprogram>", padded).
		lp.Program, lp.Include, lp.Line = logpointKeyFromLocation(x.Location.IncludePosition.Name, x.Location.IncludePosition.URI)
	}
	return lp
}

// logpointKeyFromLocation derives program/include/line from the location block
// of a single-logpoint document. adtcore:name holds "<include><padding><main program>"
// and the URI fragment holds the line.
func logpointKeyFromLocation(name, uri string) (program, include string, line int) {
	switch parts := strings.Fields(name); len(parts) {
	case 1:
		include = parts[0]
		program = parts[0]
	case 2:
		include = parts[0]
		program = parts[1]
	}
	if idx := strings.Index(uri, "#start="); idx >= 0 {
		rest := uri[idx+len("#start="):]
		if end := strings.IndexAny(rest, ",;&"); end >= 0 {
			rest = rest[:end]
		}
		line, _ = strconv.Atoi(rest)
	}
	return program, include, line
}

// logKeysXML mirrors ST SDLP_ADT_LOG_SUBKEYS.
type logKeysXML struct {
	Base         string `xml:"base,attr"`
	ProgVersions []struct {
		GeneratedAt string `xml:"generatedAt,attr"`
		Keys        []struct {
			Value    string `xml:"value,attr"`
			Calls    string `xml:"calls,attr"`
			LastCall string `xml:"lastCall,attr"`
			Links    []struct {
				Href string `xml:"href,attr"`
				Rel  string `xml:"rel,attr"`
			} `xml:"link"`
		} `xml:"key"`
	} `xml:"progVersion"`
}

// ParseLogpointLogKeys parses a DLP log keys document. Field URIs are resolved
// against the document's xml:base (the logpoint's own URI).
func ParseLogpointLogKeys(data []byte) ([]LogpointLogKey, error) {
	var doc logKeysXML
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing logpoint log keys: %w", err)
	}

	keys := make([]LogpointLogKey, 0)
	for _, pv := range doc.ProgVersions {
		for _, k := range pv.Keys {
			key := LogpointLogKey{
				GeneratedAt: pv.GeneratedAt,
				Value:       k.Value,
				LastCall:    k.LastCall,
			}
			if k.Calls != "" {
				key.Calls, _ = strconv.Atoi(strings.TrimSpace(k.Calls))
			}
			for _, link := range k.Links {
				switch {
				case strings.HasSuffix(link.Rel, "/logfields"):
					key.FieldsURI = joinLogpointHref(doc.Base, link.Href)
				case strings.HasSuffix(link.Rel, "/sqltrace"):
					key.SQLTraceURI = joinLogpointHref(doc.Base, link.Href)
				}
			}
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// joinLogpointHref resolves a relative log href against the xml:base of the
// log keys document.
func joinLogpointHref(base, href string) string {
	if href == "" || strings.HasPrefix(href, "/sap/bc/adt/") {
		return href
	}
	base = strings.TrimSuffix(base, "/")
	if base == "" {
		return href
	}
	if !strings.HasPrefix(href, "/") {
		href = "/" + href
	}
	return base + href
}

// logFieldsXML mirrors ST SDLP_ADT_LOG_FIELDS.
type logFieldsXML struct {
	FieldList struct {
		Fields []struct {
			Kind  string `xml:"kind,attr"`
			Name  string `xml:"name,attr"`
			Value struct {
				InnerXML string `xml:",innerxml"`
			} `xml:"value"`
		} `xml:"field"`
	} `xml:"fieldList"`
}

// ParseLogpointLogFields parses a DLP logged-fields document and renders the
// recorded values readably.
func ParseLogpointLogFields(data []byte) ([]LogpointLogField, error) {
	var doc logFieldsXML
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing logpoint log fields: %w", err)
	}

	fields := make([]LogpointLogField, 0, len(doc.FieldList.Fields))
	for _, f := range doc.FieldList.Fields {
		value, abapType, truncated := RenderLogpointValue(f.Value.InnerXML)
		fields = append(fields, LogpointLogField{
			Name:      f.Name,
			Kind:      f.Kind,
			Value:     value,
			Type:      abapType,
			Truncated: truncated,
		})
	}
	return fields, nil
}

// RenderLogpointValue turns the compact value XML written by
// CL_DLP_RESULT_HANDLER into a readable string. The grammar is:
//
//	<e v="value" y="abapType" [t="true"]/>   elementary field
//	<s [t="true"]><c>node</c>...</s>         structure, positional components
//	<t [t="true"]><c>node</c>...</t>         internal table, one <c> per row
//
// Component names are not part of the wire format, so structures and tables
// render positionally as [a, b, c]. abapType is only set for an elementary
// root value; truncated reports the kernel's t="true" marker anywhere in the
// tree. Unparsable input is returned unchanged so nothing is silently lost.
func RenderLogpointValue(innerXML string) (value, abapType string, truncated bool) {
	trimmed := strings.TrimSpace(innerXML)
	if trimmed == "" {
		return "", "", false
	}

	dec := xml.NewDecoder(strings.NewReader(trimmed))
	rendered, kind, trunc, nodes, err := renderLogpointNodes(dec, 0)
	// An empty rendering is a valid value (an initial string, a blank
	// character field); only input without any value node is returned raw.
	if err != nil || nodes == 0 {
		return trimmed, "", false
	}
	return rendered, kind, trunc
}

// logpointValueMaxDepth guards against pathological nesting in the value XML.
const logpointValueMaxDepth = 32

// renderLogpointNodes renders the sibling nodes up to the next closing element.
// It returns the joined rendering, the ABAP type of a single elementary node,
// whether any node was marked truncated, and how many value nodes it rendered.
func renderLogpointNodes(dec *xml.Decoder, depth int) (string, string, bool, int, error) {
	if depth > logpointValueMaxDepth {
		return "", "", false, 0, fmt.Errorf("logpoint value nested deeper than %d levels", logpointValueMaxDepth)
	}

	var parts []string
	var abapType string
	var truncated bool

	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return "", "", false, 0, err
		}

		start, ok := tok.(xml.StartElement)
		if !ok {
			if _, closing := tok.(xml.EndElement); closing {
				break
			}
			continue
		}

		part, kind, trunc, err := renderLogpointElement(dec, start, depth)
		if err != nil {
			return "", "", false, 0, err
		}
		truncated = truncated || trunc
		if kind != "" {
			abapType = kind
		}
		parts = append(parts, part)
	}

	if len(parts) != 1 {
		abapType = ""
	}
	return strings.Join(parts, ", "), abapType, truncated, len(parts), nil
}

// renderLogpointElement renders one value node and consumes it completely.
func renderLogpointElement(dec *xml.Decoder, start xml.StartElement, depth int) (string, string, bool, error) {
	var rawValue, abapType string
	truncated := false
	for _, attr := range start.Attr {
		switch attr.Name.Local {
		case "v":
			rawValue = attr.Value
		case "y":
			abapType = attr.Value
		case "t":
			truncated = strings.EqualFold(attr.Value, "true")
		}
	}

	switch start.Name.Local {
	case "e":
		// Elementary values are consumed by Skip; SAP pads character fields.
		if err := dec.Skip(); err != nil && !errors.Is(err, io.EOF) {
			return "", "", false, err
		}
		rendered := strings.TrimRight(rawValue, " ")
		if truncated {
			rendered += "..."
		}
		return rendered, abapType, truncated, nil

	case "s", "t":
		inner, _, innerTruncated, _, err := renderLogpointNodes(dec, depth+1)
		if err != nil {
			return "", "", false, err
		}
		truncated = truncated || innerTruncated
		suffix := ""
		if truncated {
			suffix = ", ..."
		}
		return "[" + inner + suffix + "]", "", truncated, nil

	default:
		// "value" (the writer's own root) and "c" (a component wrapper) are
		// pass-through containers; anything unexpected is treated the same way.
		inner, kind, innerTruncated, _, err := renderLogpointNodes(dec, depth+1)
		if err != nil {
			return "", "", false, err
		}
		return inner, kind, truncated || innerTruncated, nil
	}
}

// logServersXML mirrors ST SDLP_ADT_LOG_SERVERS.
type logServersXML struct {
	CollectedLogs string `xml:"collectedLogs,attr"`
	Success       struct {
		Servers []struct {
			Name string `xml:"name,attr"`
		} `xml:"server"`
	} `xml:"success"`
	Unreached struct {
		Servers []struct {
			Name string `xml:"name,attr"`
		} `xml:"server"`
	} `xml:"unreached"`
	Failed struct {
		Failures []struct {
			Server       string `xml:"server,attr"`
			ReturnCode   string `xml:"returnCode,attr"`
			ErrorMessage string `xml:"errorMessage,attr"`
		} `xml:"failure"`
	} `xml:"failed"`
}

// ParseLogpointCollectionSummary parses a DLP log transfer summary document.
func ParseLogpointCollectionSummary(data []byte) (*LogpointCollectionSummary, error) {
	var doc logServersXML
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing logpoint log transfer summary: %w", err)
	}

	summary := &LogpointCollectionSummary{}
	if doc.CollectedLogs != "" {
		summary.CollectedLogs, _ = strconv.Atoi(strings.TrimSpace(doc.CollectedLogs))
	}
	for _, s := range doc.Success.Servers {
		summary.Success = append(summary.Success, s.Name)
	}
	for _, s := range doc.Unreached.Servers {
		summary.Unreached = append(summary.Unreached, s.Name)
	}
	for _, f := range doc.Failed.Failures {
		summary.Failures = append(summary.Failures, LogpointCollectionFailure{
			Server:       f.Server,
			ReturnCode:   f.ReturnCode,
			ErrorMessage: f.ErrorMessage,
		})
	}
	return summary, nil
}

// locationCheckXML mirrors ST SDLP_ADT_LOCATION_CHECK.
type locationCheckXML struct {
	Possible string `xml:"possible,attr"`
	Message  string `xml:"message,attr"`
	Location struct {
		IncludePosition struct {
			URI string `xml:"uri,attr"`
		} `xml:"includePosition"`
		MainProgram struct {
			URI string `xml:"uri,attr"`
		} `xml:"mainProgram"`
	} `xml:"location"`
}

// ParseLogpointLocationCheck parses a DLP location check document.
func ParseLogpointLocationCheck(data []byte) (*LogpointLocationCheck, error) {
	var doc locationCheckXML
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing logpoint location check: %w", err)
	}
	return &LogpointLocationCheck{
		Possible:       strings.EqualFold(strings.TrimSpace(doc.Possible), "true"),
		Message:        doc.Message,
		SourceURI:      doc.Location.IncludePosition.URI,
		MainProgramURI: doc.Location.MainProgram.URI,
	}, nil
}

// describeLogpointError annotates 403/404 on the /dlp tree, where the usual
// cause is a missing DLP authorization (CL_DLP_AUTHORITY) rather than a wrong
// URL: without it CL_DLP_ADT_RES_APP does not even register the resources.
// A 404 that names a missing logpoint is a genuine not-found and stays as is.
func describeLogpointError(err error) error {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return err
	}
	switch apiErr.StatusCode {
	case http.StatusForbidden:
	case http.StatusNotFound:
		if strings.Contains(apiErr.Message, "ExceptionResourceNotFound") {
			return err
		}
	default:
		return err
	}
	return fmt.Errorf("%w (dynamic logpoints are gated by CL_DLP_AUTHORITY — check the user's debugging authorization and that the /dlp resources appear in the ADT discovery document)", apiErr)
}
