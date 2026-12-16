package main

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/oisee/vibing-steampunk/embedded/deps"
	installer "github.com/oisee/vibing-steampunk/internal/install"
	"github.com/oisee/vibing-steampunk/pkg/adt"
	"github.com/spf13/cobra"
)

// runInstallAbapGitDev installs abapGit's developer version through the
// injector (embedded/deps/inject.go): it writes ZABAPGIT_INJECT and its
// payload programs, runs the injector as a background job, waits for it and
// reports what the job wrote. abapGit's own offline import does the work.
func runInstallAbapGitDev(cmd *cobra.Command) error {
	targetPackage, _ := cmd.Flags().GetString("package")
	if targetPackage == "" {
		targetPackage = "$ZGIT_DEV"
	}
	injectorPackage, _ := cmd.Flags().GetString("injector-package")
	injectorPackage = strings.ToUpper(strings.TrimSpace(injectorPackage))
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	wait, _ := cmd.Flags().GetDuration("wait")

	standalone, err := deps.StandaloneSource()
	if err != nil {
		return err
	}
	devZip, err := deps.RequireDependencyZIP("abapgit-dev")
	if err != nil {
		return err
	}
	inj, err := deps.BuildInjector(standalone, devZip, targetPackage)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Install abapGit developer version %s into %s\n", inj.Version, inj.Package)
	fmt.Fprintf(os.Stderr, "=================================================\n\n")
	fmt.Fprintf(os.Stderr, "Payload: abapGit offline zip, %d bytes, sha256 %s\n", inj.ZipBytes, inj.SHA256)
	fmt.Fprintf(os.Stderr, "Injector programs (package %s):\n", injectorPackage)
	for _, p := range inj.Programs {
		fmt.Fprintf(os.Stderr, "  %-22s %8d characters\n", p.Name, len(p.Source))
	}
	fmt.Fprintf(os.Stderr, "Then: background job %s runs abapGit's offline import into %s.\n\n", deps.InjectorName, inj.Package)
	// Local, part of the plan, before the system is resolved or contacted.
	if err := runZipLint(cmd, os.Stderr, "embedded:abapgit-dev+standalone", func() ([]lintSource, error) {
		srcs, err := zipABAPSources(devZip)
		return append(srcs, lintSource{Name: "zabapgit_standalone.prog.abap", Source: standalone}), err
	}); err != nil {
		return err
	}

	params, err := resolveSystemParams(cmd)
	if err != nil {
		if dryRun {
			// The plan above needs no system; the reads below do.
			fmt.Fprintf(os.Stderr, "No SAP system (%v): the checks on SAP are skipped.\nDry run - no changes made.\n", err)
			return nil
		}
		return err
	}
	// abapGit's import runs inside the job and writes into the target package
	// on the SAP side, where the client's package guard never sees it. So both
	// packages are checked here, before the first request.
	destinations, err := deps.DestinationPackages(devZip, inj.Package)
	if err != nil {
		return err
	}
	if err := checkAbapGitDevPackages(cliSafety(params), destinations, injectorPackage); err != nil {
		return err
	}
	client, err := getClient(params)
	if err != nil {
		return err
	}
	budget, err := resolveCallTimeout(cmd)
	if err != nil {
		return err
	}
	ctx := context.Background()

	if dryRun {
		dryRunAbapGitDev(ctx, client, devZip, destinations, injectorPackage)
		fmt.Fprintf(os.Stderr, "\nDry run - no changes made.\n")
		return nil
	}

	// abapGit already there: the injector would only re-import it.
	// A failed check is not "absent": without --reinstall the install stops.
	if reinstall, _ := cmd.Flags().GetBool("reinstall"); !reinstall {
		res, qerr := client.RunQuery(ctx, "SELECT clsname FROM seoclass WHERE clsname = 'ZCL_ABAPGIT_REPO_SRV'", 1)
		if qerr != nil {
			return fmt.Errorf("checking whether abapGit is installed (ZCL_ABAPGIT_REPO_SRV): %w; "+
				"--reinstall imports without this check", qerr)
		}
		if len(res.Rows) > 0 {
			fmt.Fprintf(os.Stderr, "abapGit's global classes exist already (ZCL_ABAPGIT_REPO_SRV); nothing to do.\n"+
				"--reinstall imports the embedded version again (objects the zip lacks are kept).\n")
			return nil
		}
	}

	// The injector refuses an online repository on the target, or one on a
	// super- or subpackage, but only after its programs are written and its
	// job has started. Read the repositories first and refuse here.
	if err := preflightAbapGitRepos(ctx, client.RunQuery, destinations); err != nil {
		return err
	}

	// abapGit's migration rewrites an outdated ZIF_APACK_MANIFEST where it is.
	if err := checkApackManifestPackage(ctx, cliSafety(params), client.TADIRPackage); err != nil {
		return err
	}

	if injectorPackage != "$TMP" {
		if _, err := installer.EnsurePackage(ctx, client, injectorPackage, "abapGit injector"); err != nil {
			return fmt.Errorf("package %s: %w", injectorPackage, err)
		}
	}
	fmt.Fprintf(os.Stderr, "Writing the injector...\n")
	for _, p := range inj.Programs {
		fmt.Fprintf(os.Stderr, "  %s ... ", p.Name)
		desc := "abapGit injector payload"
		if p.Name == deps.InjectorName {
			desc = installer.FitDescription("abapGit injector: developer version into " + inj.Package)
		}
		objCtx, cancel := withWriteBudget(ctx, budget)
		_, err := installer.DeploySource(objCtx, client, "PROG", p.Name, p.Source, &adt.WriteSourceOptions{
			Package:     injectorPackage,
			Description: desc,
			Mode:        adt.WriteModeUpsert,
		})
		cancel()
		if err != nil {
			fmt.Fprintf(os.Stderr, "FAILED\n")
			return fmt.Errorf("writing %s: %w", p.Name, err)
		}
		fmt.Fprintf(os.Stderr, "OK\n")
	}

	fmt.Fprintf(os.Stderr, "\nStarting background job %s...\n", deps.InjectorName)
	// The default risk level, harmless. A risk level only declares what a
	// test does, and the client setting (SAUNIT_CLIENT_SETUP) caps which
	// ones may run: on a trial the cap is harmless, so DANGEROUS was never
	// executed. JOB_OPEN/JOB_CLOSE commit their job under harmless (checked
	// live on Trial 2025: the job ran and finished).
	res, err := client.ExecuteABAP(ctx, injectorJobABAP, nil)
	if err != nil {
		return fmt.Errorf("starting the injector job: %w", err)
	}
	jobCount := ""
	if m := jobCountRe.FindStringSubmatch(strings.Join(res.Output, " ")); m != nil {
		jobCount = m[1]
	}
	if !res.Success || jobCount == "" {
		return fmt.Errorf("starting the injector job: %s %s", res.Message, strings.Join(res.Output, "; "))
	}
	fmt.Fprintf(os.Stderr, "  job %s/%s released\n", deps.InjectorName, jobCount)

	job, err := waitForJob(ctx, client, deps.InjectorName, jobCount, wait)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "  job %s (%s)\n\n", job.StatusText, job.Duration)

	lines := injectorSpoolLines(ctx, client, job)
	for _, l := range lines {
		fmt.Fprintf(os.Stderr, "  %s\n", l)
	}
	outcome := injectorOutcome(lines)
	if job.Status != "F" || outcome != "" {
		if outcome == "" {
			outcome = "the job did not finish"
		}
		return fmt.Errorf("abapGit injection failed: %s (job %s/%s; its log: vsp jobs log %s %s; "+
			"the injector programs are kept in %s)",
			outcome, deps.InjectorName, jobCount, deps.InjectorName, jobCount, injectorPackage)
	}
	// Installed: the injector has done its job, and abapGit's own ZABAPGIT
	// replaces it. Removing it leaves no runnable import behind.
	removeInjector(ctx, client, inj)
	fmt.Fprintf(os.Stderr, "\nabapGit %s is installed in %s.\nNext: vsp install zadt-vsp (deploys the git service on it).\n",
		inj.Version, inj.Package)
	return nil
}

var jobCountRe = regexp.MustCompile(`JOBCOUNT=(\d{8})`)

// injectorJobABAP releases ZABAPGIT_INJECT as a background job to start
// at once and returns its number (lv_result and return_value( ) are
// ExecuteABAP's).
const injectorJobABAP = `DATA lv_jobcount TYPE tbtcjob-jobcount.
CALL FUNCTION 'JOB_OPEN'
  EXPORTING jobname = 'ZABAPGIT_INJECT'
  IMPORTING jobcount = lv_jobcount
  EXCEPTIONS OTHERS = 1.
IF sy-subrc <> 0.
  return_value( |JOB_OPEN failed, sy-subrc { sy-subrc }| ).
  RETURN.
ENDIF.
SUBMIT zabapgit_inject VIA JOB 'ZABAPGIT_INJECT' NUMBER lv_jobcount AND RETURN.
CALL FUNCTION 'JOB_CLOSE'
  EXPORTING jobcount = lv_jobcount jobname = 'ZABAPGIT_INJECT' strtimmed = abap_true
  EXCEPTIONS OTHERS = 1.
IF sy-subrc <> 0.
  return_value( |JOB_CLOSE failed, sy-subrc { sy-subrc }| ).
  RETURN.
ENDIF.
lv_result = |JOBCOUNT={ lv_jobcount }|.`

// removeInjector deletes the injector's programs, the payload parts first.
// A failure is reported, not returned: abapGit is installed either way.
func removeInjector(ctx context.Context, client *adt.Client, inj *deps.Injector) {
	fmt.Fprintf(os.Stderr, "\nRemoving the injector...\n")
	for _, p := range inj.Programs {
		url := adt.GetObjectURL(adt.ObjectTypeProgram, p.Name, "")
		if note, err := client.DeleteObjectGated(ctx, url, ""); err != nil {
			fmt.Fprintf(os.Stderr, "  %s: not removed: %v\n", p.Name, err)
		} else if note != "" {
			fmt.Fprintf(os.Stderr, "  %s removed (%s)\n", p.Name, note)
		} else {
			fmt.Fprintf(os.Stderr, "  %s removed\n", p.Name)
		}
	}
}

// checkAbapGitDevPackages refuses a destination package of the import (the
// target and the subpackages abapGit creates under it) or the injector
// package when it is outside --allowed-packages, and $TMP, where abapGit's
// first-start migration creates its own objects.
func checkAbapGitDevPackages(safety adt.SafetyConfig, destinations []string, injector string) error {
	for _, p := range destinations {
		if err := safety.CheckPackage(p); err != nil {
			return fmt.Errorf("install abapgit --edition dev: target package: %w", err)
		}
	}
	if err := safety.CheckPackage(injector); err != nil {
		return fmt.Errorf("install abapgit --edition dev: injector package: %w", err)
	}
	// abapGit's first-start migration, which the injector runs before the
	// import, creates its persistence table and ZIF_APACK_MANIFEST in $TMP.
	if err := safety.CheckPackage("$TMP"); err != nil {
		return fmt.Errorf("install abapgit --edition dev: abapGit's first-start objects go to $TMP: %w", err)
	}
	return nil
}

// waitForJob polls TBTCO until the job is finished or cancelled.
func waitForJob(ctx context.Context, client *adt.Client, name, count string, wait time.Duration) (*adt.Job, error) {
	deadline := time.Now().Add(wait)
	failures := 0
	for {
		jobs, err := client.Jobs(ctx, adt.JobFilter{Name: name, Limit: 20})
		if err != nil {
			// one failed poll is not the job failing: it keeps running, so try
			// again on the next round and give up only with the deadline
			failures++
			if failures >= 3 || time.Now().After(deadline) {
				return nil, fmt.Errorf("reading job %s/%s: %w; the job may still run, follow it with vsp jobs list --name %s", name, count, err, name)
			}
			jobs = nil
		} else {
			failures = 0
		}
		for i := range jobs {
			if jobs[i].Count == count && (jobs[i].Status == "F" || jobs[i].Status == "A") {
				return &jobs[i], nil
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("job %s/%s still runs after %s; follow it with vsp jobs list --name %s", name, count, wait, name)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for job %s/%s: %w; it may still run, follow it with vsp jobs list --name %s", name, count, ctx.Err(), name)
		case <-time.After(15 * time.Second):
		}
	}
}

// injectorSpoolLines is what the injector wrote: its "INJECT ..." lines.
func injectorSpoolLines(ctx context.Context, client *adt.Client, job *adt.Job) []string {
	var lines []string
	for _, step := range job.Steps {
		if step.Spool == 0 {
			continue
		}
		sp, err := client.Spool(ctx, step.Spool)
		if err != nil || sp.List == nil {
			continue
		}
		for _, l := range strings.Split(sp.List.Text(), "\n") {
			if l = strings.TrimSpace(l); strings.HasPrefix(l, "INJECT ") {
				lines = append(lines, l)
			}
		}
	}
	return lines
}

// injectorOutcome is "" when the injector reported DONE with no errors,
// otherwise what went wrong.
func injectorOutcome(lines []string) string {
	for _, l := range lines {
		if strings.HasPrefix(l, "INJECT ERROR") {
			return strings.TrimPrefix(l, "INJECT ")
		}
	}
	for _, l := range lines {
		if strings.HasPrefix(l, "INJECT DONE ") {
			if strings.HasPrefix(l, "INJECT DONE errors=0 ") {
				return ""
			}
			return "abapGit reported errors: " + strings.TrimPrefix(l, "INJECT DONE ")
		}
	}
	return "the injector wrote no result (no INJECT DONE in its spool)"
}

// checkApackManifestPackage refuses the install when, with --allowed-packages
// set, an existing ZIF_APACK_MANIFEST sits in a package outside the list:
// abapGit's first-start migration, which the injector runs, rewrites an
// outdated one in place. A failed lookup refuses too. Without an allowlist it
// sends nothing.
func checkApackManifestPackage(ctx context.Context, safety adt.SafetyConfig,
	tadirPackage func(context.Context, string, string) (string, error)) error {
	if len(safety.AllowedPackages) == 0 {
		return nil
	}
	pkg, err := tadirPackage(ctx, "INTF", "ZIF_APACK_MANIFEST")
	if err != nil {
		return fmt.Errorf("install abapgit --edition dev: reading the package of ZIF_APACK_MANIFEST, which abapGit's migration may rewrite: %w", err)
	}
	if pkg == "" {
		return nil // created in $TMP, which checkAbapGitDevPackages requires
	}
	if err := safety.CheckPackage(pkg); err != nil {
		return fmt.Errorf("install abapgit --edition dev: ZIF_APACK_MANIFEST, which abapGit's migration may rewrite: %w", err)
	}
	return nil
}
