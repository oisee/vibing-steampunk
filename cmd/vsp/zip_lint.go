package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/oisee/vibing-steampunk/pkg/abaplint"
)

// The fast lint pass of import-zip and install abapgit: a local parse of
// every ABAP source of the zip with pkg/abaplint, before anything is sent
// to SAP. Advisory by default (a summary on stderr); --lint-strict refuses
// before the first request; --skip-lint leaves it out.

// zipLintMaxBytes bounds the source the pass parses (abapGit's developer
// edition is ~10 MB). Past it the rest is not parsed, and the summary says so.
const zipLintMaxBytes = 64 << 20

type lintSource struct {
	Name   string
	Source string
}

type zipLintProblem struct {
	File string
	abaplint.ParseProblem
}

type zipLintReport struct {
	Files      int
	Statements int
	Problems   []zipLintProblem
	FilesWith  int
	NotParsed  int // files left out past zipLintMaxBytes
	Elapsed    time.Duration
}

// zipABAPSources returns the zip's *.abap entries, in name order.
func zipABAPSources(data []byte) ([]lintSource, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("lint: not a zip: %w", err)
	}
	var out []lintSource
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !strings.HasSuffix(strings.ToLower(f.Name), ".abap") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("lint: %s: %w", f.Name, err)
		}
		b, err := io.ReadAll(io.LimitReader(rc, zipLintMaxBytes+1))
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("lint: %s: %w", f.Name, err)
		}
		out = append(out, lintSource{Name: f.Name, Source: string(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// lintSources parses srcs, the files in parallel; the report keeps their
// order.
func lintSources(srcs []lintSource) *zipLintReport {
	start := time.Now()
	r := &zipLintReport{}
	var take []lintSource
	total := 0
	for _, s := range srcs {
		if total+len(s.Source) > zipLintMaxBytes {
			r.NotParsed++
			continue
		}
		total += len(s.Source)
		take = append(take, s)
	}
	type result struct {
		problems []abaplint.ParseProblem
		n        int
	}
	results := make([]result, len(take))
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < min(runtime.GOMAXPROCS(0), len(take)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				results[i].problems, results[i].n = abaplint.ParseCheck(take[i].Source)
			}
		}()
	}
	for i := range take {
		next <- i
	}
	close(next)
	wg.Wait()
	for i, res := range results {
		r.Files++
		r.Statements += res.n
		if len(res.problems) > 0 {
			r.FilesWith++
		}
		for _, p := range res.problems {
			r.Problems = append(r.Problems, zipLintProblem{File: take[i].Name, ParseProblem: p})
		}
	}
	r.Elapsed = time.Since(start)
	return r
}

// embeddedLint keeps the report on an embedded zip, which cannot change
// while the process runs: parsed once.
var embeddedLint sync.Map // key -> *zipLintReport

// Summary is the one line the pass prints.
func (r *zipLintReport) Summary() string {
	var b strings.Builder
	if len(r.Problems) == 0 {
		fmt.Fprintf(&b, "lint: %d statements in %d files parsed, none unparsed (%s)", r.Statements, r.Files, r.Elapsed.Round(time.Millisecond))
	} else {
		p := r.Problems[0]
		fmt.Fprintf(&b, "lint: %d statements not parsed in %d files (first: %s:%d %s: %s)",
			len(r.Problems), r.FilesWith, p.File, p.Row, p.Kind, p.Text)
	}
	if r.NotParsed > 0 {
		fmt.Fprintf(&b, "; %d files not parsed, over the %d MB limit", r.NotParsed, zipLintMaxBytes>>20)
	}
	return b.String()
}

// runZipLint runs the pass as the command's --skip-lint and --lint-strict
// say, writing the summary to w. It sends nothing: call it before the first
// request.
// A non-empty embeddedKey names an embedded zip, whose report is kept.
func runZipLint(cmd *cobra.Command, w io.Writer, embeddedKey string, srcs func() ([]lintSource, error)) error {
	if skip, _ := cmd.Flags().GetBool("skip-lint"); skip {
		fmt.Fprintln(w, "lint: skipped (--skip-lint)")
		return nil
	}
	var r *zipLintReport
	if v, ok := embeddedLint.Load(embeddedKey); ok && embeddedKey != "" {
		r = v.(*zipLintReport)
	} else {
		list, err := srcs()
		if err != nil {
			return err
		}
		r = lintSources(list)
		if embeddedKey != "" {
			embeddedLint.Store(embeddedKey, r)
		}
	}
	fmt.Fprintln(w, r.Summary())
	if strict, _ := cmd.Flags().GetBool("lint-strict"); strict && len(r.Problems) > 0 {
		return fmt.Errorf("lint: %d statements not parsed, refused before anything was sent (--lint-strict; --skip-lint leaves the pass out)", len(r.Problems))
	}
	return nil
}

func addZipLintFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("skip-lint", false, "Leave out the local parse of the zip's ABAP sources")
	cmd.Flags().Bool("lint-strict", false, "Refuse, before anything is sent, when the local parse finds statements it cannot parse")
}
