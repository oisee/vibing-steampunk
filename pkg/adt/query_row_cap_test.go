package adt

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestDatapreviewCapsExtraRows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/sap/bc/adt/core/discovery" {
			w.Header().Set("X-CSRF-Token", "test-token")
			return
		}
		limit := request.URL.Query().Get("rowNumber")
		if request.Method != http.MethodPost || (limit != "2" && limit != strconv.Itoa(UnlimitedRows)) {
			t.Errorf("unexpected datapreview request %s %s", request.Method, request.URL)
		}
		_, _ = io.WriteString(w, `<tableData><columns><metadata name="CODE"/><dataSet><data>001</data><data>002</data><data>003</data></dataSet></columns></tableData>`)
	}))
	defer server.Close()
	client := NewClient(server.URL, "user", "pass")
	for _, name := range []string{"table", "SQL"} {
		t.Run(name, func(t *testing.T) {
			for _, limit := range []int{2, UnlimitedRows} {
				var result *TableContentsResult
				var err error
				if name == "table" {
					result, err = client.GetTableContents(t.Context(), "T000", limit, "")
				} else {
					result, err = client.RunQuery(t.Context(), "SELECT * FROM T000", limit)
				}
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Rows) != min(limit, 3) || len(result.Columns) != 1 || result.Rows[1]["CODE"] != "002" {
					t.Fatalf("rowNumber=%d result=%+v", limit, result)
				}
			}
		})
	}
}
