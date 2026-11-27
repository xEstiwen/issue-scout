package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSplitList(t *testing.T) {
	got := splitList(" a/b , ,c/d,")
	if want := []string{"a/b", "c/d"}; !reflect.DeepEqual(got, want) {
		t.Errorf("splitList = %q, want %q", got, want)
	}
	if got := splitList(""); got != nil {
		t.Errorf("splitList(\"\") = %q, want nil", got)
	}
}

func TestRepoListFromFlagAndFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repos.txt")
	body := "# core\nx/one\n\n  y/two  # trailing note\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := repoList("a/b", path)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a/b", "x/one", "y/two"}; !reflect.DeepEqual(got, want) {
		t.Errorf("repoList = %q, want %q", got, want)
	}
	if _, err := repoList("", filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("missing file was not reported")
	}
}

func TestTokenFromEnvironment(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "  abc  ")
	t.Setenv("GH_TOKEN", "other")
	got, err := token()
	if err != nil || got != "abc" {
		t.Errorf("token = %q, %v; want abc", got, err)
	}
	t.Setenv("GITHUB_TOKEN", "")
	if got, err := token(); err != nil || got != "other" {
		t.Errorf("fallback token = %q, %v; want other", got, err)
	}
}

func TestRunRejectsBadInput(t *testing.T) {
	for name, args := range map[string][]string{
		"no repos":   {},
		"bad format": {"-repos", "a/b", "-format", "xml"},
		"bad flag":   {"-nope"},
	} {
		if err := run(args); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}
