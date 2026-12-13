package embedded

import (
	"regexp"
	"strings"
	"testing"
)

// A string template on a table, structure or reference component (an ALV
// colour or style column) ends the runner's job step with
// STRG_ILLEGAL_DATA_TYPE, which CATCH cannot stop, so no rows come back.
// Those kinds must be routed away before the row loop formats anything.
func TestReportRunnerSkipsDeepComponentsBeforeFormatting(t *testing.T) {
	src := strings.ToLower(ZvspReportRunner)
	format := strings.Index(src, "|{ <gv_field> }|")
	if format < 0 {
		t.Fatal("runner no longer formats components with a string template; update this test")
	}
	for _, kind := range []string{"typekind_table", "typekind_struct1", "typekind_struct2", "typekind_oref", "typekind_dref"} {
		at := strings.Index(src, "cl_abap_typedescr=>"+kind)
		if at < 0 || at > format {
			t.Errorf("components of %s are formatted with a string template; skip them first", kind)
		}
	}
}

// stmtIndex returns the first statement at or after from whose lower-cased,
// whitespace-normalised text contains every needle, or -1.
func stmtIndex(stmts []string, from int, needles ...string) int {
	for i := from; i >= 0 && i < len(stmts); i++ {
		s := strings.ToLower(stmts[i])
		ok := true
		for _, n := range needles {
			if !strings.Contains(s, n) {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

// The VSPA/VSPR rows are keyed by jobcount alone and live a day, but
// jobcounts repeat across days and job names. A stale row must never be
// handed to another job: runReport clears both keys right after JOB_OPEN,
// both rows carry the job name, and the readers honour a row only when the
// name matches.
func TestReportRowsAreBoundToTheJobName(t *testing.T) {
	svc := abapStatements(ZclVspReportService)

	open := stmtIndex(svc, 0, "call function 'bapi_xbp_job_open'")
	openErr := stmtIndex(svc, open, "'job_open_error'")
	export := stmtIndex(svc, openErr, "export report =", "to database indx(zv)")
	if open < 0 || openErr < 0 || export < 0 {
		t.Fatalf("runReport no longer opens a job and exports its request (open %d, error %d, export %d); update this test", open, openErr, export)
	}
	for _, prefix := range []string{"vspa", "vspr"} {
		key := stmtIndex(svc, openErr, "= |"+prefix+"{ lv_jobcount }|")
		if key < 0 || key > export {
			t.Errorf("runReport does not build the %s key between JOB_OPEN and the EXPORT", strings.ToUpper(prefix))
			continue
		}
		variable := strings.TrimSpace(strings.SplitN(strings.ToLower(svc[key]), "=", 2)[0])
		del := stmtIndex(svc, key+1, "delete from database indx(zv) id "+variable)
		if del < 0 || del > export {
			t.Errorf("runReport does not delete a stale %s row before the EXPORT", strings.ToUpper(prefix))
		}
	}
	if !strings.Contains(strings.ToLower(svc[export]), "jobname = lv_jobname") {
		t.Errorf("the VSPR request does not carry the job name: %q", svc[export])
	}

	imp := stmtIndex(svc, 0, "import alv =", "from database indx(zv)")
	if imp < 0 {
		t.Fatal("getJobStatus no longer imports the ALV; update this test")
	}
	m := regexp.MustCompile(`jobname = (\w+)`).FindStringSubmatch(strings.ToLower(svc[imp]))
	if m == nil {
		t.Fatalf("getJobStatus imports the ALV without its job name: %q", svc[imp])
	}
	check := stmtIndex(svc, imp+1, "if ", m[1]+" <> lv_jobname")
	if check < 0 || check > imp+2 || stmtIndex(svc, check+1, "clear lv_alv") != check+1 {
		t.Error("getJobStatus returns the ALV without checking the stored job name")
	}

	run := abapStatements(ZvspReportRunner)
	rimp := stmtIndex(run, 0, "import report =", "from database indx(zv)")
	if rimp < 0 {
		t.Fatal("runner no longer imports its request; update this test")
	}
	rm := regexp.MustCompile(`jobname = (\w+)`).FindStringSubmatch(strings.ToLower(run[rimp]))
	if rm == nil {
		t.Fatalf("runner imports its request without the job name: %q", run[rimp])
	}
	rcheck := stmtIndex(run, rimp+1, "if ", rm[1]+" <> gv_jobname")
	submit := stmtIndex(run, 0, "submit (gv_report)")
	if rcheck < 0 || submit < 0 || rcheck > submit || !strings.Contains(strings.ToLower(run[rcheck+1]), "type 'e'") {
		t.Error("runner SUBMITs a request without checking that it belongs to its own job")
	}
	rexp := stmtIndex(run, 0, "export alv =", "to database indx(zv)")
	if rexp < 0 || !strings.Contains(strings.ToLower(run[rexp]), "jobname = gv_jobname") {
		t.Error("runner exports the ALV without its job name")
	}
}

// A data cluster spans several INDX lines (SRTF2 0, 1, ...). The sweep reads
// at most 100 rows, so it must select line 0 only: otherwise one big ALV
// fills the batch and is "deleted" once per line.
func TestReportSweepCountsEachClusterOnce(t *testing.T) {
	svc := abapStatements(ZclVspReportService)
	sel := stmtIndex(svc, 0, "from indx", "up to 100 rows")
	if sel < 0 {
		t.Fatal("the INDX sweep no longer selects UP TO 100 ROWS; update this test")
	}
	if !strings.Contains(strings.ToLower(svc[sel]), "srtf2 = 0") {
		t.Errorf("the sweep selects every cluster line: %q", svc[sel])
	}
}
