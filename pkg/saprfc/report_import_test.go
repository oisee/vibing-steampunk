package saprfc

import (
	"context"
	"strings"
	"testing"
)

// The job runner itself refuses the import dispatcher, before it touches the
// connection (nil here), for any caller that skipped its entry check.
func TestRunReportWithRefusesImportReports(t *testing.T) {
	for _, r := range []string{"RDDIMPDP", "RDDIMPDP_CLIENT_000"} {
		_, err := RunReportWith(context.Background(), nil, ReportRequest{Report: r})
		if err == nil || !strings.Contains(err.Error(), "never runs a transport import") {
			t.Errorf("%s: %v", r, err)
		}
	}
}
