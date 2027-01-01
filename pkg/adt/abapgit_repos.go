package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// AbapGitADTRepo is a repository registered in the abapGit of the system.
type AbapGitADTRepo struct {
	Key        string     `json:"key"`
	Package    string     `json:"package"`
	URL        string     `json:"url"`
	Branch     string     `json:"branch,omitempty"`
	CreatedBy  string     `json:"createdBy,omitempty"`
	CreatedAt  *time.Time `json:"createdAt,omitempty"`
	PulledBy   string     `json:"pulledBy,omitempty"`
	PulledAt   *time.Time `json:"pulledAt,omitempty"` // missing: never pulled
	Status     string     `json:"status,omitempty"`
	StatusText string     `json:"statusText,omitempty"`
}

// ListAbapGitRepos lists the abapGit repositories; those of one package when packageName is set.
// It needs the abapGit ADT backend on the system.
func (c *Client) ListAbapGitRepos(ctx context.Context, packageName string) ([]AbapGitADTRepo, error) {
	if err := c.checkSafety(OpRead, "ListAbapGitRepos"); err != nil {
		return nil, err
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/abapgit/repos", &RequestOptions{
		Method: http.MethodGet,
		Accept: "application/abapgit.adt.repos.v2+xml",
	})
	if IsNotFoundError(err) {
		return nil, fmt.Errorf("this system has no abapGit ADT backend (github.com/abapGit/ADT_Backend): %w", err)
	}
	if err != nil {
		return nil, fmt.Errorf("listing abapGit repositories: %w", err)
	}
	var doc struct {
		Repos []struct {
			Key        string `xml:"key"`
			Package    string `xml:"package"`
			URL        string `xml:"url"`
			Branch     string `xml:"branchName"`
			CreatedBy  string `xml:"createdBy"`
			CreatedAt  string `xml:"createdAt"`
			PulledBy   string `xml:"deserializedBy"`
			PulledAt   string `xml:"deserializedAt"`
			Status     string `xml:"status"`
			StatusText string `xml:"statusText"`
		} `xml:"repository"`
	}
	if err := xml.Unmarshal(resp.Body, &doc); err != nil {
		return nil, fmt.Errorf("parsing abapGit repositories: %w", err)
	}
	repos := []AbapGitADTRepo{}
	for _, r := range doc.Repos {
		if packageName != "" && !strings.EqualFold(packageName, r.Package) {
			continue
		}
		repos = append(repos, AbapGitADTRepo{
			Key: r.Key, Package: r.Package, URL: withoutUserInfo(r.URL), Branch: strings.TrimPrefix(r.Branch, "refs/heads/"),
			CreatedBy: r.CreatedBy, CreatedAt: abapTimestamp(r.CreatedAt), PulledBy: r.PulledBy, PulledAt: abapTimestamp(r.PulledAt),
			Status: r.Status, StatusText: r.StatusText,
		})
	}
	return repos, nil
}

// withoutUserInfo drops a user and password that somebody put into a repository URL.
// A URL that cannot be parsed may hide one too, so nothing of it is returned.
func withoutUserInfo(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(unreadable URL)"
	}
	if u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}

// abapTimestamp reads a TIMESTAMPL such as 20200130121100.563083; nil when it is initial (0.0).
func abapTimestamp(raw string) *time.Time {
	t, err := time.Parse("20060102150405", raw)
	if err != nil {
		return nil
	}
	return &t
}
