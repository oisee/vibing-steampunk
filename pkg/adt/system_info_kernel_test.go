package adt

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// #441: the kernel is not in CVERS. GetSystemInfo used to read SAP_ABA's
// release and report it as the kernel. It must not query SAP_ABA for that, and
// must leave KernelRelease empty rather than fill it with a component release.
func TestGetSystemInfoDoesNotReportSAPABAAsKernel(t *testing.T) {
	var (
		mu      sync.Mutex
		queries []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-csrf-token", "AbCdEfGhIjKlMnOpQrStUv==")
		if r.URL.Path != "/sap/bc/adt/datapreview/freestyle" {
			_, _ = w.Write([]byte("ok"))
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		queries = append(queries, string(body))
		mu.Unlock()
		// Every CVERS query gets an answer, so a SAP_ABA query would succeed
		// and its release would land somewhere if it were still sent.
		_, _ = w.Write([]byte(previewXML([]string{"MANDT", "MTEXT", "LOGSYS", "RELEASE", "EXTRELEASE", "COMPONENT"},
			[]string{"001", "Test", "A4HCLNT001", "75I", "0003", "SAP_ABA"})))
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, "developer", "secret", WithClient("001"))
	info, err := c.GetSystemInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if info.KernelRelease != "" {
		t.Errorf("KernelRelease = %q, want empty: CVERS holds no kernel release", info.KernelRelease)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, q := range queries {
		if strings.Contains(q, "SAP_ABA") {
			t.Errorf("GetSystemInfo still queries SAP_ABA: %s", q)
		}
	}
}
