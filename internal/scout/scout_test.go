package scout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

func node(number int, opts ...func(*map[string]any)) map[string]any {
	n := map[string]any{
		"number":        number,
		"title":         fmt.Sprintf("issue %d", number),
		"url":           fmt.Sprintf("https://example.test/%d", number),
		"createdAt":     now.Add(-30 * 24 * time.Hour).Format(time.RFC3339),
		"updatedAt":     now.Add(-10 * 24 * time.Hour).Format(time.RFC3339),
		"comments":      map[string]int{"totalCount": 0},
		"reactions":     map[string]int{"totalCount": 0},
		"assignees":     map[string]int{"totalCount": 0},
		"labels":        map[string]any{"nodes": []map[string]string{{"name": "good first issue"}}},
		"timelineItems": map[string]any{"nodes": []any{}},
	}
	for _, o := range opts {
		o(&n)
	}
	return n
}

func withAssignee(n *map[string]any) { (*n)["assignees"] = map[string]int{"totalCount": 1} }

func withBody(body string) func(*map[string]any) {
	return func(n *map[string]any) { (*n)["body"] = body }
}

func withComments(c int) func(*map[string]any) {
	return func(n *map[string]any) { (*n)["comments"] = map[string]int{"totalCount": c} }
}

func withLabels(names ...string) func(*map[string]any) {
	return func(n *map[string]any) {
		var l []map[string]string
		for _, s := range names {
			l = append(l, map[string]string{"name": s})
		}
		(*n)["labels"] = map[string]any{"nodes": l}
	}
}

func withPR(state string) func(*map[string]any) {
	return func(n *map[string]any) {
		ev := map[string]any{"__typename": "CrossReferencedEvent", "source": map[string]string{"__typename": "PullRequest", "state": state}}
		(*n)["timelineItems"] = map[string]any{"nodes": []any{ev}}
	}
}

func withIssueRef(n *map[string]any) {
	ev := map[string]any{"__typename": "CrossReferencedEvent", "source": map[string]string{"__typename": "Issue", "state": "OPEN"}}
	(*n)["timelineItems"] = map[string]any{"nodes": []any{ev}}
}

func withConnectedPR(state string) func(*map[string]any) {
	return func(n *map[string]any) {
		ev := map[string]any{"__typename": "ConnectedEvent", "subject": map[string]string{"__typename": "PullRequest", "state": state}}
		(*n)["timelineItems"] = map[string]any{"nodes": []any{ev}}
	}
}

func repo(name string, stars int, archived bool, issues ...map[string]any) json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"nameWithOwner":  name,
		"stargazerCount": stars,
		"isArchived":     archived,
		"issues":         map[string]any{"nodes": issues},
	})
	return b
}

func numbers(is []Issue) []int {
	var out []int
	for _, i := range is {
		out = append(out, i.Number)
	}
	return out
}

func TestCollectDropsTakenIssues(t *testing.T) {
	data := map[string]json.RawMessage{
		"a0l0": repo("o/r", 5000, false,
			node(1),
			node(2, withAssignee),
			node(3, withPR("OPEN")),
			node(4, withPR("MERGED")),
			node(5, withConnectedPR("OPEN")),
			node(6, withIssueRef),
			node(7, withPR("CLOSED")),
		),
	}
	got, err := Collect(data, now)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(numbers(got)) != "[1 6 7]" {
		t.Fatalf("kept %v, want [1 6 7]", numbers(got))
	}
	for _, is := range got {
		if is.Number == 7 && is.ClosedPRs != 1 {
			t.Errorf("issue 7 ClosedPRs = %d, want 1", is.ClosedPRs)
		}
	}
}

func TestCollectSkipsArchivedAndMergesDuplicates(t *testing.T) {
	data := map[string]json.RawMessage{
		"a0l0":      repo("o/live", 500, false, node(1)),
		"a0l1":      repo("o/live", 500, false, node(1), node(2)),
		"a1l0":      repo("o/dead", 500, true, node(9)),
		"missing":   json.RawMessage("null"),
		"rateLimit": json.RawMessage(`{"cost":1}`),
	}
	got, err := Collect(data, now)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(numbers(got)) != "[1 2]" {
		t.Fatalf("kept %v, want [1 2]", numbers(got))
	}
}

func TestCollectRejectsMalformedRepo(t *testing.T) {
	if _, err := Collect(map[string]json.RawMessage{"a0l0": json.RawMessage(`[]`)}, now); err == nil {
		t.Fatal("want decode error")
	}
}

func TestScore(t *testing.T) {
	tests := []struct {
		name string
		is   Issue
		want float64
	}{
		{"fresh good first issue", Issue{Labels: []string{"good first issue"}, Updated: now.Add(-24 * time.Hour)}, 3 + 2 + 1},
		{"label match is case-insensitive", Issue{Labels: []string{"Help Wanted"}, Comments: 1, Updated: now.Add(-24 * time.Hour)}, 2 + 1 + 1},
		{"long thread is penalised", Issue{Labels: []string{"bug"}, Comments: 20, Updated: now.Add(-24 * time.Hour)}, 1},
		{"very long thread is penalised more", Issue{Labels: []string{"bug"}, Comments: 62, Updated: now.Add(-24 * time.Hour)}, 0},
		{"stale", Issue{Labels: []string{"bug"}, Comments: 5, Updated: now.Add(-400 * 24 * time.Hour)}, 0},
		{"reactions are capped", Issue{Reactions: 50, Comments: 5, Updated: now.Add(-200 * 24 * time.Hour)}, 2.5},
		{"big repo adds reach", Issue{Stars: 10000, Comments: 5, Updated: now.Add(-200 * 24 * time.Hour)}, 2},
		{"small repo adds nothing", Issue{Stars: 50, Comments: 5, Updated: now.Add(-200 * 24 * time.Hour)}, 0},
		{"closed attempts hurt", Issue{ClosedPRs: 2, Comments: 5, Updated: now.Add(-200 * 24 * time.Hour)}, -3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			is := tc.is
			Score(&is, now)
			if is.Score != tc.want {
				t.Errorf("score = %v, want %v (%v)", is.Score, tc.want, is.Why)
			}
			if len(is.Why) == 0 && tc.want != 0 {
				t.Error("score changed without a recorded reason")
			}
		})
	}
}

func TestCollectOrdersByScoreThenName(t *testing.T) {
	data := map[string]json.RawMessage{
		"a0l0": repo("o/b", 0, false, node(2, withLabels("bug"), withComments(5)), node(1, withLabels("good first issue"))),
		"a1l0": repo("o/a", 0, false, node(3, withLabels("good first issue"))),
	}
	got, err := Collect(data, now)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, is := range got {
		order = append(order, fmt.Sprintf("%s#%d", is.Repo, is.Number))
	}
	if strings.Join(order, " ") != "o/a#3 o/b#1 o/b#2" {
		t.Fatalf("order = %v", order)
	}
}

func TestValidation(t *testing.T) {
	for _, ok := range []string{"golang/go", "a/b", "my-org/my.repo_1", "x1/y-z"} {
		if err := ValidateRepo(ok); err != nil {
			t.Errorf("ValidateRepo(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "nope", "a/b/c", `a/b") { x }`, "a b/c", "-a/b", "a/", "/b", "a/b\n"} {
		if ValidateRepo(bad) == nil {
			t.Errorf("ValidateRepo(%q) accepted", bad)
		}
	}
	if ValidateLabel("good first issue") != nil || ValidateLabel("type: bug") != nil {
		t.Error("ordinary labels rejected")
	}
	for _, bad := range []string{"", `a"b`, `a\b`, "a\nb", strings.Repeat("x", 51)} {
		if ValidateLabel(bad) == nil {
			t.Errorf("ValidateLabel(%q) accepted", bad)
		}
	}
}

func TestBuildQuery(t *testing.T) {
	q := BuildQuery([]string{"a/b", "c/d"}, []string{"bug", "help wanted"}, 15)
	if n := strings.Count(q, "repository(owner:"); n != 4 {
		t.Errorf("%d repository selections, want 4 (2 repos x 2 labels)", n)
	}
	for _, want := range []string{`owner: "a", name: "b"`, `labels: ["help wanted"]`, "first: 15", "rateLimit"} {
		if !strings.Contains(q, want) {
			t.Errorf("query is missing %q", want)
		}
	}
	if strings.Count(q, "{") != strings.Count(q, "}") {
		t.Error("unbalanced braces in generated query")
	}
}

type fakeQuerier struct {
	queries []string
	fail    bool
	warn    []string
}

func (f *fakeQuerier) Query(_ context.Context, q string, out any) ([]string, error) {
	f.queries = append(f.queries, q)
	if f.fail {
		return nil, errors.New("boom")
	}
	n := len(f.queries)
	data := map[string]json.RawMessage{
		"a0l0": repo(fmt.Sprintf("o/r%d", n), 1000, false, node(n, withComments(0))),
	}
	b, _ := json.Marshal(data)
	return f.warn, json.Unmarshal(b, out)
}

func TestRunBatchesRepos(t *testing.T) {
	f := &fakeQuerier{warn: []string{"heads up"}}
	repos := []string{"o/a", "o/b", "o/c", "o/d", "o/e"}
	got, warns, err := Run(context.Background(), f, Options{Repos: repos, Labels: []string{"bug"}, Batch: 2, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.queries) != 3 {
		t.Errorf("%d requests for 5 repos in batches of 2, want 3", len(f.queries))
	}
	if len(got) != 3 || len(warns) != 3 {
		t.Errorf("issues=%d warnings=%d, want 3 and 3", len(got), len(warns))
	}
}

func TestRunMinScoreFilter(t *testing.T) {
	f := &fakeQuerier{}
	got, _, err := Run(context.Background(), f, Options{Repos: []string{"o/a"}, Labels: []string{"bug"}, MinScore: 100, Now: now})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %d issues, err %v; want none", len(got), err)
	}
}

func TestRunValidatesInputBeforeAnyRequest(t *testing.T) {
	f := &fakeQuerier{}
	if _, _, err := Run(context.Background(), f, Options{Repos: []string{"bad repo"}, Labels: []string{"bug"}}); err == nil {
		t.Fatal("want error for bad repo")
	}
	if _, _, err := Run(context.Background(), f, Options{Repos: []string{"o/a"}, Labels: []string{`x"`}}); err == nil {
		t.Fatal("want error for bad label")
	}
	if len(f.queries) != 0 {
		t.Errorf("%d requests were sent despite invalid input", len(f.queries))
	}
}

func TestRunNamesTheFailingBatch(t *testing.T) {
	f := &fakeQuerier{fail: true}
	_, _, err := Run(context.Background(), f, Options{Repos: []string{"o/a", "o/b"}, Labels: []string{"bug"}, Now: now})
	if err == nil || !strings.Contains(err.Error(), "o/a, o/b") {
		t.Fatalf("err = %v, want it to name the repositories", err)
	}
}

func TestWriters(t *testing.T) {
	issues := []Issue{
		{Repo: "o/r", Number: 7, Title: strings.Repeat("long ", 30), Score: 6.5, Comments: 2},
		{Repo: "o/r", Number: 8, Title: "short", Score: 3},
	}
	var buf bytes.Buffer
	if err := WriteTable(&buf, issues, 1); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "SCORE") || !strings.Contains(out, "#7") || strings.Contains(out, "#8") || !strings.Contains(out, "…") {
		t.Errorf("unexpected table:\n%s", out)
	}

	buf.Reset()
	if err := WriteJSON(&buf, nil); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(buf.String()) != "[]" {
		t.Errorf("empty JSON = %q, want []", buf.String())
	}
	buf.Reset()
	if err := WriteJSON(&buf, issues); err != nil {
		t.Fatal(err)
	}
	var back []Issue
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil || len(back) != 2 {
		t.Fatalf("round trip: %v, %d issues", err, len(back))
	}
}

func withCommentNodes(nodes ...[2]string) func(*map[string]any) {
	return func(n *map[string]any) {
		var list []map[string]string
		for _, c := range nodes {
			list = append(list, map[string]string{"authorAssociation": c[0], "body": c[1]})
		}
		(*n)["comments"] = map[string]any{"totalCount": len(list), "nodes": list}
	}
}

func collectOne(t *testing.T, n map[string]any) Issue {
	t.Helper()
	got, err := Collect(map[string]json.RawMessage{"a0l0": repo("o/r", 5000, false, n)}, now)
	if err != nil || len(got) != 1 {
		t.Fatalf("collect: %v %+v", err, got)
	}
	return got[0]
}

func TestClaimedIssuesAreDetected(t *testing.T) {
	claims := []string{
		"I'd like to take this one if no one else is on it.",
		"Hi! I'll take this.",
		"Can I work on this?",
		"I'm working on it",
		"I'd like to pick this up, want to check the approach first",
		"Happy to send a PR for this",
		"Please assign this to me",
		"I can pick this up next week",
		"Hi @pjbgf, I can help with this if no one has started working on a fix yet",
		"I can help with this",
		"I can work on this",
		"happy to pick this up",
		"I'd like to work on this",
	}
	for _, body := range claims {
		is := collectOne(t, node(1, withCommentNodes([2]string{"NONE", body})))
		if !is.Claimed {
			t.Errorf("not detected as claimed: %q", body)
		}
	}
	for _, body := range []string{"Thanks, this also happens on Linux.", "I could reproduce it on 1.2", "Any update on this?", "can someone help with this?"} {
		if is := collectOne(t, node(1, withCommentNodes([2]string{"NONE", body}))); is.Claimed {
			t.Errorf("false claim detected: %q", body)
		}
	}
}

func TestFixAnnouncedInIssueBodyIsAClaim(t *testing.T) {
	for _, body := range []string{
		"With v4.3.2 the command instead attempts a request. I am working on a small fix for Helm 4.",
		"I'm working on a fix.",
		"I'll send a PR shortly.",
	} {
		if is := collectOne(t, node(1, withBody(body))); !is.Claimed {
			t.Errorf("not detected as claimed: %q", body)
		}
	}
	// Reporters describe their setup in the body; only an announced fix counts.
	for _, body := range []string{"I'm working on a monorepo with 40 modules.", "It stopped working on it after the upgrade."} {
		if is := collectOne(t, node(1, withBody(body))); is.Claimed {
			t.Errorf("false claim detected: %q", body)
		}
	}
}

func TestDeclinedOnlyCountsFromPeopleWithHistory(t *testing.T) {
	text := "This is intentional, the supplier is applied to every package."
	for _, assoc := range []string{"OWNER", "MEMBER", "COLLABORATOR", "CONTRIBUTOR"} {
		if is := collectOne(t, node(1, withCommentNodes([2]string{assoc, text}))); !is.Declined {
			t.Errorf("%s comment was not treated as a decline", assoc)
		}
	}
	for _, assoc := range []string{"NONE", "FIRST_TIME_CONTRIBUTOR", "FIRST_TIMER"} {
		if is := collectOne(t, node(1, withCommentNodes([2]string{assoc, text}))); is.Declined {
			t.Errorf("%s comment has no history in the project and must not count as a decline", assoc)
		}
	}
	for _, body := range []string{"Working as designed.", "this is by design", "Not a bug, sorry", "wontfix", "expected behavior"} {
		if is := collectOne(t, node(1, withCommentNodes([2]string{"MEMBER", body}))); !is.Declined {
			t.Errorf("decline phrase not detected: %q", body)
		}
	}
}

func TestClaimAndDeclinePenaltiesAreVisible(t *testing.T) {
	plain := collectOne(t, node(1))
	claimed := collectOne(t, node(1, withCommentNodes([2]string{"NONE", "I'll take this"})))
	declined := collectOne(t, node(1, withCommentNodes([2]string{"MEMBER", "This is intentional"})))
	if claimed.Score >= plain.Score-3 || declined.Score >= plain.Score-4 {
		t.Errorf("scores plain=%v claimed=%v declined=%v", plain.Score, claimed.Score, declined.Score)
	}
	if !strings.Contains(strings.Join(claimed.Why, "|"), "offered to take") || !strings.Contains(strings.Join(declined.Why, "|"), "intentional") {
		t.Errorf("reasons missing: %v %v", claimed.Why, declined.Why)
	}
}

func TestQueryAsksForRecentComments(t *testing.T) {
	q := BuildQuery([]string{"a/b"}, []string{"bug"}, 10)
	if !strings.Contains(q, "comments(last: 10)") || !strings.Contains(q, "authorAssociation") {
		t.Error("query does not request comment bodies and author association")
	}
}
