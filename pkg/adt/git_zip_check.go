package adt

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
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

// CheckGitZipObjects reads, for each of the zip's objects (at most
// GitZipCheckLimit), whether it exists: a GET of its ADT URL, 404 is
// missing. Read-only. It stops at the first 401 or 403: the rest is then
// unchecked, and no logon is retried.
func (c *Client) CheckGitZipObjects(ctx context.Context, objects []GitZipObject) *GitZipCheck {
	out := &GitZipCheck{Total: len(objects), Missing: []GitZipObject{}}
	stopped := ""
	for i, o := range objects {
		if i >= GitZipCheckLimit {
			out.Note = fmt.Sprintf("only the first %d of %d objects were checked", GitZipCheckLimit, len(objects))
			break
		}
		u, ok := GitObjectURL(o.Type, o.Name)
		if !ok || stopped != "" || ctx.Err() != nil {
			out.Unchecked = append(out.Unchecked, o)
			continue
		}
		out.Checked++
		_, err := c.transport.Request(ctx, u, &RequestOptions{Method: http.MethodGet, Accept: "application/*"})
		var apiErr *APIError
		switch {
		case err == nil:
			out.Present++
		case errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound && !IsRouterNotFound(err):
			out.Missing = append(out.Missing, o)
		case errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden):
			stopped = fmt.Sprintf("stopped at HTTP %d", apiErr.StatusCode)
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
