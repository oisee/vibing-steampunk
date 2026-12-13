package adt

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// GitZipCheckLimit is how many of a zip's objects CheckGitZipObjects reads
// at most: one GET each.
const GitZipCheckLimit = 200

// GitZipCheck is which of a zip's objects exist on the system, read after
// an import that failed or stopped partway: abapGit aborts on the first
// DDIC error, and the objects after it never arrive.
type GitZipCheck struct {
	// Checked is how many objects were read; Present answered 200.
	Checked int `json:"checked"`
	Present int `json:"present"`
	// Missing answered 404: not created.
	Missing []GitZipObject `json:"missing"`
	// Unchecked have no ADT URL here, or their read said neither yes nor no.
	Unchecked []GitZipObject `json:"unchecked,omitempty"`
	// Total is the zip's object count; above GitZipCheckLimit the rest is
	// not read.
	Total int    `json:"total"`
	Note  string `json:"note,omitempty"`
}

// GitImportNeedsZipCheck says whether an import ended so that some of the
// zip's objects may not have arrived: the job ended without a result, the
// import failed partway, or abapGit's log has errors.
func GitImportNeedsZipCheck(st *GitImportStatus) bool {
	if st == nil {
		return false
	}
	if st.State == GitJobFailed {
		return true
	}
	return st.Result != nil && (st.Result.Outcome == GitFailed || st.Result.Outcome == GitImportedWithErrors)
}

// GitZipCheckBudget bounds the whole check.
const GitZipCheckBudget = 30 * time.Second

// gitZipAltURL is the other ADT collection a TADIR type can live in: a PROG
// may be an include, a TABL a structure or an append. GitObjectURL gives
// only the usual one.
func gitZipAltURL(objType, name string) (string, bool) {
	enc := url.PathEscape(strings.ToLower(name))
	switch strings.ToUpper(objType) {
	case "PROG":
		if strings.HasPrefix(name, "/") {
			enc = url.PathEscape(strings.ToUpper(name))
		}
		return "/sap/bc/adt/programs/includes/" + enc, true
	case "TABL":
		return "/sap/bc/adt/ddic/structures/" + enc, true
	}
	return "", false
}

// gitZipProbe is one existence read.
type gitZipProbe int

const (
	gitZipPresent gitZipProbe = iota
	gitZipAbsent
	gitZipInconclusive // this object only
	gitZipStop         // auth refused, transport error or 5xx: stop the check
)

// probe GETs u once: a 401 comes straight back, credentials are sent once.
func (c *Client) gitZipProbe(ctx context.Context, u string) (gitZipProbe, string) {
	_, err := c.transport.Request(ctx, u, &RequestOptions{Method: http.MethodGet, Accept: "application/*", noBasicAuthRetry: true})
	var apiErr *APIError
	switch {
	case err == nil:
		return gitZipPresent, ""
	case !errors.As(err, &apiErr):
		return gitZipStop, "stopped at a transport error: " + err.Error()
	case apiErr.StatusCode == http.StatusNotFound && !IsRouterNotFound(err):
		return gitZipAbsent, ""
	case apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden || apiErr.StatusCode >= 500:
		return gitZipStop, fmt.Sprintf("stopped at HTTP %d", apiErr.StatusCode)
	}
	return gitZipInconclusive, ""
}

// CheckGitZipObjects reads, for each of the zip's objects (at most
// GitZipCheckLimit, within GitZipCheckBudget), whether it exists: a GET of
// its ADT URL, and for a PROG or TABL that is not there, of the other
// collection it may live in; missing only when every address answers 404.
// Read-only. It stops at the first 401, 403, 5xx or transport error, and
// a 401 is never retried with the same credentials; whatever is left is
// unchecked.
func (c *Client) CheckGitZipObjects(ctx context.Context, objects []GitZipObject) *GitZipCheck {
	ctx, cancel := context.WithTimeout(ctx, GitZipCheckBudget)
	defer cancel()
	out := &GitZipCheck{Total: len(objects), Missing: []GitZipObject{}}
	stopped := ""
	for i, o := range objects {
		if i >= GitZipCheckLimit {
			out.Note = fmt.Sprintf("only the first %d of %d objects were checked", GitZipCheckLimit, len(objects))
			break
		}
		if stopped == "" && ctx.Err() != nil {
			stopped = "stopped: the check ran out of time"
		}
		u, ok := GitObjectURL(o.Type, o.Name)
		if !ok || stopped != "" {
			out.Unchecked = append(out.Unchecked, o)
			continue
		}
		out.Checked++
		res, why := c.gitZipProbe(ctx, u)
		if res == gitZipAbsent {
			if alt, ok := gitZipAltURL(o.Type, o.Name); ok {
				res, why = c.gitZipProbe(ctx, alt)
			}
		}
		switch res {
		case gitZipPresent:
			out.Present++
		case gitZipAbsent:
			out.Missing = append(out.Missing, o)
		case gitZipStop:
			if ctx.Err() != nil {
				why = "stopped: the check ran out of time"
			}
			stopped = why
			out.Unchecked = append(out.Unchecked, o)
		default:
			out.Unchecked = append(out.Unchecked, o)
		}
	}
	if stopped != "" {
		out.Note = strings.TrimPrefix(out.Note+"; "+stopped, "; ")
	}
	return out
}

// Summary is the check in one line: "not created: TYPE NAME, ...".
func (r *GitZipCheck) Summary() string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	if len(r.Missing) == 0 {
		fmt.Fprintf(&b, "no object of the zip is missing (%d of %d found)", r.Present, r.Total)
	} else {
		b.WriteString("not created: " + joinGitZipObjects(r.Missing))
	}
	if len(r.Unchecked) > 0 {
		b.WriteString("; not checked: " + joinGitZipObjects(r.Unchecked))
	}
	if r.Note != "" {
		b.WriteString(" (" + r.Note + ")")
	}
	return b.String()
}

func joinGitZipObjects(objs []GitZipObject) string {
	parts := make([]string, len(objs))
	for i, o := range objs {
		parts[i] = o.Type + " " + o.Name
	}
	return strings.Join(parts, ", ")
}
