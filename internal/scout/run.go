package scout

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
)

type Querier interface {
	Query(ctx context.Context, query string, out any) ([]string, error)
}

type Options struct {
	Repos    []string
	Labels   []string
	PerLabel int
	Batch    int
	MinScore float64
	Now      time.Time
}

func Run(ctx context.Context, q Querier, o Options) (issues []Issue, warnings []string, err error) {
	if o.Batch <= 0 {
		o.Batch = 3
	}
	if o.PerLabel <= 0 {
		o.PerLabel = 30
	}
	for _, r := range o.Repos {
		if err := ValidateRepo(r); err != nil {
			return nil, nil, err
		}
	}
	for _, l := range o.Labels {
		if err := ValidateLabel(l); err != nil {
			return nil, nil, err
		}
	}

	for start := 0; start < len(o.Repos); start += o.Batch {
		end := min(start+o.Batch, len(o.Repos))
		chunk := o.Repos[start:end]
		var data map[string]json.RawMessage
		warns, err := q.Query(ctx, BuildQuery(chunk, o.Labels, o.PerLabel), &data)
		if err != nil {
			return issues, warnings, fmt.Errorf("repos %s: %w", strings.Join(chunk, ", "), err)
		}
		warnings = append(warnings, warns...)
		got, err := Collect(data, o.Now)
		if err != nil {
			return issues, warnings, err
		}
		issues = append(issues, got...)
	}

	filtered := issues[:0]
	for _, is := range issues {
		if is.Score >= o.MinScore {
			filtered = append(filtered, is)
		}
	}
	sortIssues(filtered)
	return filtered, warnings, nil
}

func sortIssues(is []Issue) {
	sort.Slice(is, func(i, j int) bool { return less(is[i], is[j]) })
}

func less(a, b Issue) bool {
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	if a.Repo != b.Repo {
		return a.Repo < b.Repo
	}
	return a.Number < b.Number
}

func WriteTable(w io.Writer, issues []Issue, limit int) error {
	if limit > 0 && len(issues) > limit {
		issues = issues[:limit]
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "SCORE\tREPO\tISSUE\tCOMMENTS\tTITLE")
	for _, is := range issues {
		_, _ = fmt.Fprintf(tw, "%.1f\t%s\t#%d\t%d\t%s\n", is.Score, is.Repo, is.Number, is.Comments, truncate(is.Title, 70))
	}
	return tw.Flush()
}

func WriteJSON(w io.Writer, issues []Issue) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if issues == nil {
		issues = []Issue{}
	}
	return enc.Encode(issues)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
