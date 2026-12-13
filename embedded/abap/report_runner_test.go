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

// reportMethod returns the statements of one method, failing when it is gone.
func reportMethod(t *testing.T, stmts []string, name string) []string {
	t.Helper()
	out := methodStatements(stmts, strings.ToUpper(name))
	if len(out) == 0 {
		t.Fatalf("method %s not found; update this test", name)
	}
	return out
}

// Jobcounts repeat across job names, so the VSPA/VSPR rows are keyed by the
// jobcount AND the job name (VSP<kind><jobcount><YYMMDDHHMM>), the service
// and the runner build the key the same way, and a jobcount-only key is
// never used again.
func TestReportRowKeysCarryJobNameAndCount(t *testing.T) {
	svc := abapStatements(ZclVspReportService)
	key := reportMethod(t, svc, "build_row_key")
	for _, want := range [][]string{
		{"strlen( lv_name ) <> 16", "strlen( lv_count ) <> 8"},
		{"lv_name(4) <> 'vsp_'", "lv_name+4 cn '0123456789'", "lv_count cn '0123456789'"},
		{"lv_stamp = lv_name+6(10)"},
		{"rv_key = |vsp{ iv_kind }{ lv_count }{ lv_stamp }|"},
	} {
		if stmtIndex(key, 0, want...) < 0 {
			t.Errorf("build_row_key lost %q", want)
		}
	}
	run := abapStatements(ZvspReportRunner)
	for _, want := range [][]string{
		{"strlen( gv_name ) <> 16", "strlen( gv_count ) <> 8"},
		{"gv_name(4) <> 'vsp_'", "gv_name+4 cn '0123456789'", "gv_count cn '0123456789'"},
		{"gv_stamp = gv_name+6(10)"},
		{"gv_key = |vspr{ gv_count }{ gv_stamp }|"},
		{"gv_key = |vspa{ gv_count }{ gv_stamp }|"},
	} {
		if stmtIndex(run, 0, want...) < 0 {
			t.Errorf("runner key differs from build_row_key: lost %q", want)
		}
	}
	jobcountOnly := regexp.MustCompile(`(?i)\|vsp[ar]\{ *\w+ *\}\|`)
	for name, src := range map[string]string{"ZCL_VSP_REPORT_SERVICE": ZclVspReportService, "ZVSP_REPORT_RUNNER": ZvspReportRunner} {
		for _, st := range abapStatements(src) {
			if jobcountOnly.MatchString(st) {
				t.Errorf("%s keys an INDX row by jobcount alone: %q", name, st)
			}
		}
	}
	for _, method := range []string{"handle_run_report", "handle_get_job_status"} {
		if stmtIndex(reportMethod(t, svc, method), 0, "build_row_key(", "iv_jobname = lv_jobname", "iv_jobcount = lv_jobcount") < 0 {
			t.Errorf("%s does not key its rows with build_row_key( jobname, jobcount )", method)
		}
	}
}

// Both rows store the job name, and nothing is honoured or deleted under a
// key until the stored name is ours.
func TestReportRowsAreBoundToTheJobName(t *testing.T) {
	svc := abapStatements(ZclVspReportService)

	rr := reportMethod(t, svc, "handle_run_report")
	export := stmtIndex(rr, 0, "export report =", "to database indx(zv)")
	if export < 0 {
		t.Fatal("runReport no longer exports its request; update this test")
	}
	if !strings.Contains(strings.ToLower(rr[export]), "jobname = lv_jobname") {
		t.Errorf("the VSPR request does not carry the job name: %q", rr[export])
	}
	clear := stmtIndex(rr, 0, "clear_stale_row( iv_key = lv_key", "clear_stale_row( iv_key = lv_alv_row_key")
	if clear < 0 || clear > export {
		t.Error("runReport does not clear stale rows under both keys before the EXPORT")
	}
	if stmtIndex(rr, 0, "delete from database indx(zv)") >= 0 {
		t.Error("runReport deletes an INDX row without checking whose it is")
	}

	cs := reportMethod(t, svc, "clear_stale_row")
	imp := stmtIndex(cs, 0, "import jobname = lv_job", "from database indx(zv) id iv_key")
	check := stmtIndex(cs, 0, "if lv_job <> iv_jobname")
	del := stmtIndex(cs, 0, "delete from database indx(zv) id iv_key")
	if imp < 0 || check < imp || del < check || stmtIndex(cs, check+1, "return") != check+1 {
		t.Error("clear_stale_row deletes a row before checking that it names our job")
	}

	st := reportMethod(t, svc, "handle_get_job_status")
	aimp := stmtIndex(st, 0, "import alv =", "from database indx(zv)")
	if aimp < 0 {
		t.Fatal("getJobStatus no longer imports the ALV; update this test")
	}
	m := regexp.MustCompile(`jobname = (\w+)`).FindStringSubmatch(strings.ToLower(st[aimp]))
	if m == nil {
		t.Fatalf("getJobStatus imports the ALV without its job name: %q", st[aimp])
	}
	acheck := stmtIndex(st, aimp+1, "if ", m[1]+" <> lv_jobname")
	if acheck < 0 || acheck > aimp+2 || stmtIndex(st, acheck+1, "clear lv_alv") != acheck+1 {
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
	rdel := stmtIndex(run, 0, "delete from database indx(zv) id gv_key")
	if rdel < 0 || rdel < rcheck {
		t.Error("runner deletes its request before checking the stored job name")
	}
	if rdel+1 >= len(run) || strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(run[rdel+1]), "."))) != "commit work" || rdel+1 >= submit {
		t.Error("runner must COMMIT its request delete before the SUBMIT: an aborting report rolls the delete back")
	}
	rexp := stmtIndex(run, 0, "export alv =", "to database indx(zv)")
	if rexp < 0 || !strings.Contains(strings.ToLower(run[rexp]), "jobname = gv_jobname") {
		t.Error("runner exports the ALV without its job name")
	}
}

// A failed JOB_OPEN owns no job, so nothing may be deleted on that path;
// drop_failed_job is only for a job this open created.
func TestReportFailedOpenDeletesNoJob(t *testing.T) {
	rr := reportMethod(t, abapStatements(ZclVspReportService), "handle_run_report")
	open := stmtIndex(rr, 0, "call function 'bapi_xbp_job_open'")
	owned := stmtIndex(rr, open, "lv_key = build_row_key(")
	if open < 0 || owned < 0 {
		t.Fatal("runReport no longer opens a job and builds its key; update this test")
	}
	if drop := stmtIndex(rr, open, "drop_failed_job("); drop >= 0 && drop < owned {
		t.Errorf("runReport deletes a job after a failed JOB_OPEN: %q", rr[drop])
	}
	if stmtIndex(rr[open:owned], 0, "if sy-subrc <> 0", "lv_jobcount is initial") < 0 {
		t.Error("JOB_OPEN without a jobcount is not treated as a failure")
	}
}

// An XBP BAPI reports failure as TYPE 'E' or TYPE 'A' (abort); both must
// stop runReport at open, add step, close and start.
func TestReportXBPAbortIsAFailure(t *testing.T) {
	svc := abapStatements(ZclVspReportService)
	rr := reportMethod(t, svc, "handle_run_report")
	n := 0
	for _, st := range rr {
		s := strings.ToLower(st)
		if !strings.Contains(s, "ls_ret-type = 'e'") {
			continue
		}
		n++
		if !strings.Contains(s, "ls_ret-type = 'a'") {
			t.Errorf("TYPE 'A' is not treated as a failure: %q", st)
		}
	}
	if n != 4 {
		t.Errorf("found %d XBP result checks in runReport, want 4 (open, step, close, start)", n)
	}
	if stmtIndex(reportMethod(t, svc, "handle_get_job_status"), 0, "ls_return-type = 'e'", "ls_return-type = 'a'") < 0 {
		t.Error("getJobStatus does not treat TYPE 'A' as a failure")
	}
}

// The sweep deletes only rows in the exact form runReport writes: a 22-char
// all-digit key that rebuilds from the job name and count stored in the row,
// with a creation timestamp. A row it cannot attribute is skipped.
func TestReportSweepDeletesOnlyOwnRows(t *testing.T) {
	sw := reportMethod(t, abapStatements(ZclVspReportService), "sweep_report_rows")
	del := stmtIndex(sw, 0, "delete from database indx(zv) id ls_row-srtfd")
	if del < 0 {
		t.Fatal("the sweep no longer deletes rows; update this test")
	}
	for _, want := range [][]string{
		{"strlen( lv_srtfd ) <> 22", "lv_srtfd+4 cn '0123456789'"},
		{"import jobname = lv_row_job", "created_at = lv_created_at"},
		{"lv_created_at is initial", "build_row_key( iv_kind = lv_row_kind iv_jobname = lv_row_job iv_jobcount = lv_row_count ) <> ls_row-srtfd"},
	} {
		at := stmtIndex(sw, 0, want...)
		if at < 0 || at > del {
			t.Errorf("the sweep deletes without checking %q", want)
			continue
		}
		if strings.HasPrefix(strings.ToLower(sw[at]), "if ") && stmtIndex(sw, at+1, "continue") != at+1 {
			t.Errorf("the sweep does not skip a row failing %q", want)
		}
	}
	if stmtIndex(sw, 0, "ls_row-aedat >=") >= 0 {
		t.Error("the sweep still deletes rows without a creation timestamp by INDX date")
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
