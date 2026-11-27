package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"scout/internal/ghql"
	"scout/internal/scout"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "scout:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("scout", flag.ContinueOnError)
	repos := fs.String("repos", "", "comma separated owner/name list")
	file := fs.String("f", "", "file with one owner/name per line (# comments allowed)")
	labels := fs.String("labels", "good first issue,help wanted,bug", "comma separated labels, an issue needs at least one")
	perLabel := fs.Int("per-label", 30, "issues fetched per repository and label")
	batch := fs.Int("batch", 3, "repositories per GraphQL request")
	minScore := fs.Float64("min-score", 3, "hide issues scoring below this")
	limit := fs.Int("limit", 25, "rows to print, 0 for all")
	format := fs.String("format", "table", "table or json")
	cacheDir := fs.String("cache-dir", defaultCacheDir(), "cache directory, empty disables caching")
	ttl := fs.Duration("ttl", 6*time.Hour, "how long cached responses stay valid")
	interval := fs.Duration("interval", time.Second, "minimum time between requests")
	maxWait := fs.Duration("max-wait", 5*time.Minute, "longest rate-limit pause to sit through")
	showVersion := fs.Bool("version", false, "print version and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Println(version)
		return nil
	}

	list, err := repoList(*repos, *file)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return errors.New("no repositories given, use -repos or -f")
	}
	if *format != "table" && *format != "json" {
		return fmt.Errorf("unknown format %q", *format)
	}
	token, err := token()
	if err != nil {
		return err
	}

	client := &ghql.Client{
		URL:         ghql.DefaultURL,
		Token:       token,
		MinInterval: *interval,
		MaxRetries:  3,
		MaxWait:     *maxWait,
	}
	if *cacheDir != "" {
		client.Cache = &ghql.Cache{Dir: *cacheDir, TTL: *ttl}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	issues, warns, err := scout.Run(ctx, client, scout.Options{
		Repos:    list,
		Labels:   splitList(*labels),
		PerLabel: *perLabel,
		Batch:    *batch,
		MinScore: *minScore,
		Now:      time.Now(),
	})
	for _, w := range warns {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	if err != nil {
		return err
	}
	if *format == "json" {
		return scout.WriteJSON(os.Stdout, issues)
	}
	return scout.WriteTable(os.Stdout, issues, *limit)
}

func repoList(flagValue, path string) ([]string, error) {
	out := splitList(flagValue)
	if path != "" {
		f, err := os.Open(path) //nolint:gosec // path is the user's own flag
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line, _, _ := strings.Cut(sc.Text(), "#")
			if line = strings.TrimSpace(line); line != "" {
				out = append(out, line)
			}
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func token() (string, error) {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v, nil
		}
	}
	out, err := exec.Command("gh", "auth", "token").Output()
	if err == nil {
		if v := strings.TrimSpace(string(out)); v != "" {
			return v, nil
		}
	}
	return "", errors.New("no token: set GITHUB_TOKEN or run `gh auth login`")
}

func defaultCacheDir() string {
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "scout")
}
