package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestMovePackage(t *testing.T) {
	const uri = "/sap/bc/adt/programs/programs/zdemo_probe"
	cases := []struct {
		name, transport, proposed, want, errText string
		opts                                     []Option
		posts                                    int
	}{
		{name: "local move", posts: 2},
		{name: "proposed request", proposed: "TR-EXAMPLE", want: "TR-EXAMPLE", posts: 2, opts: []Option{WithAllowTransportableEdits()}},
		{name: "given request wins", transport: "TR-GIVEN", proposed: "TR-EXAMPLE", want: "TR-GIVEN", posts: 2, opts: []Option{WithAllowTransportableEdits()}},
		{name: "proposed request not allowed", proposed: "TR-EXAMPLE", posts: 1, errText: "TR-EXAMPLE"},
		{name: "target package not allowed", opts: []Option{WithAllowedPackages("$TMP")}, errText: "$ZDEMO"},
		{name: "present package not allowed", opts: []Option{WithAllowedPackages("$ZDEMO")}, errText: "$TMP"},
		{name: "read-only", opts: []Option{WithReadOnly()}, errText: "blocked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var steps, bodies []string
			c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.Contains(r.URL.Path, "informationsystem/search"):
					_, _ = io.WriteString(w, searchXMLFor(uri, "ZDEMO_PROBE", "$TMP"))
				case r.URL.Path == "/sap/bc/adt/refactorings":
					body, _ := io.ReadAll(r.Body)
					steps, bodies = append(steps, r.URL.Query().Get("step")), append(bodies, string(body))
					_, _ = io.WriteString(w, `<generic:genericRefactoring xmlns:generic="http://www.sap.com/adt/refactoring/genericrefactoring"><generic:transport>`+tc.proposed+`</generic:transport></generic:genericRefactoring>`)
				}
			}, tc.opts...)
			got, err := c.MovePackage(context.Background(), "prog", "zdemo_probe", "$zdemo", tc.transport)
			if len(steps) != tc.posts {
				t.Fatalf("steps = %v, want %d; err %v", steps, tc.posts, err)
			}
			if tc.errText != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errText) {
					t.Fatalf("err = %v, want %q", err, tc.errText)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, err %v, want %q", got, err, tc.want)
			}
			if steps[0] != "preview" || steps[1] != "execute" {
				t.Errorf("steps = %v", steps)
			}
			for _, part := range []string{
				`adtcore:type="PROG/P" adtcore:uri="` + uri + `"`, `adtcore:packageName="$TMP"`,
				`<generic:newPackage>$ZDEMO</generic:newPackage>`, `<generic:transport>` + tc.want + `</generic:transport>`,
			} {
				if !strings.Contains(bodies[1], part) {
					t.Errorf("execute body lacks %s:\n%s", part, bodies[1])
				}
			}
		})
	}
}
