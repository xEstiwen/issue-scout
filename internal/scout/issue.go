package scout

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

type Issue struct {
	Repo      string    `json:"repo"`
	Stars     int       `json:"stars"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Labels    []string  `json:"labels"`
	Comments  int       `json:"comments"`
	Reactions int       `json:"reactions"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	ClosedPRs int       `json:"closed_prs"`
	Claimed   bool      `json:"claimed"`
	Declined  bool      `json:"declined"`
	Score     float64   `json:"score"`
	Why       []string  `json:"why"`
}

type repoNode struct {
	NameWithOwner  string `json:"nameWithOwner"`
	StargazerCount int    `json:"stargazerCount"`
	IsArchived     bool   `json:"isArchived"`
	IsFork         bool   `json:"isFork"`
	Issues         struct {
		Nodes []issueNode `json:"nodes"`
	} `json:"issues"`
}

type prRef struct {
	Typename string `json:"__typename"`
	State    string `json:"state"`
}

type issueNode struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Comments  struct {
		TotalCount int `json:"totalCount"`
		Nodes      []struct {
			Body              string `json:"body"`
			AuthorAssociation string `json:"authorAssociation"`
		} `json:"nodes"`
	} `json:"comments"`
	Reactions struct{ TotalCount int } `json:"reactions"`
	Assignees struct{ TotalCount int } `json:"assignees"`
	Labels    struct {
		Nodes []struct{ Name string } `json:"nodes"`
	} `json:"labels"`
	TimelineItems struct {
		Nodes []struct {
			Typename string `json:"__typename"`
			Source   *prRef `json:"source"`
			Subject  *prRef `json:"subject"`
		} `json:"nodes"`
	} `json:"timelineItems"`
}

func Collect(data map[string]json.RawMessage, now time.Time) ([]Issue, error) {
	seen := map[string]*Issue{}
	for alias, raw := range data {
		if alias == "rateLimit" || string(raw) == "null" {
			continue
		}
		var r repoNode
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, fmt.Errorf("decode %s: %w", alias, err)
		}
		if r.IsArchived {
			continue
		}
		for _, n := range r.Issues.Nodes {
			key := fmt.Sprintf("%s#%d", r.NameWithOwner, n.Number)
			if _, dup := seen[key]; dup {
				continue
			}
			if is, ok := candidate(r, n); ok {
				Score(is, now)
				seen[key] = is
			}
		}
	}
	out := make([]Issue, 0, len(seen))
	for _, is := range seen {
		out = append(out, *is)
	}
	sortIssues(out)
	return out, nil
}

func candidate(r repoNode, n issueNode) (*Issue, bool) {
	if n.Assignees.TotalCount > 0 {
		return nil, false
	}
	closed := 0
	for _, t := range n.TimelineItems.Nodes {
		ref := t.Source
		if t.Typename == "ConnectedEvent" {
			ref = t.Subject
		}
		if ref == nil || ref.Typename != "PullRequest" {
			continue
		}
		switch ref.State {
		case "OPEN", "MERGED":
			return nil, false
		case "CLOSED":
			closed++
		}
	}
	is := &Issue{
		Repo:      r.NameWithOwner,
		Stars:     r.StargazerCount,
		Number:    n.Number,
		Title:     n.Title,
		URL:       n.URL,
		Comments:  n.Comments.TotalCount,
		Reactions: n.Reactions.TotalCount,
		Created:   n.CreatedAt,
		Updated:   n.UpdatedAt,
		ClosedPRs: closed,
	}
	is.Claimed, is.Declined = readComments(n)
	for _, l := range n.Labels.Nodes {
		is.Labels = append(is.Labels, l.Name)
	}
	return is, true
}

var (
	claimRe   = regexp.MustCompile(`(?i)\b(i'?ll take|i will take|i'?d like to (take|pick|work|tackle|fix|contribute)|i can (take|pick|work on|help with (this|it))|i'?m (working|going to work) on|working on (this|it)|can i (take|work on|pick)|may i (take|work)|assign (this )?to me|pick(ing)? (this|it) up|(happy|glad) to (send|open|submit) a pr|let me (take|work))`)
	declineRe = regexp.MustCompile(`(?i)(intentional|by design|working as (intended|designed)|expected behaviou?r|won'?t ?fix|not a bug|as designed)`)

	// A body describes the reporter's setup ("I'm working on a monorepo"), so
	// only an announced fix counts there.
	fixRe = regexp.MustCompile(`(?i)\b(i'?m|i am|i'?ll|i will) (working on|preparing|sending|send|opening|open|submitting|submit) (a |the )?(small |quick )?(fix|patch|pr|pull request)\b`)
)

func readComments(n issueNode) (claimed, declined bool) {
	claimed = fixRe.MatchString(n.Body)
	for _, c := range n.Comments.Nodes {
		if claimRe.MatchString(c.Body) {
			claimed = true
		}
		switch c.AuthorAssociation {
		case "OWNER", "MEMBER", "COLLABORATOR", "CONTRIBUTOR":
			if declineRe.MatchString(c.Body) {
				declined = true
			}
		}
	}
	return claimed, declined
}

func Score(is *Issue, now time.Time) {
	s := 0.0
	add := func(v float64, why string) {
		s += v
		is.Why = append(is.Why, fmt.Sprintf("%+.1f %s", v, why))
	}
	for _, l := range is.Labels {
		switch strings.ToLower(l) {
		case "good first issue":
			add(3, "good first issue")
		case "help wanted":
			add(2, "help wanted")
		case "bug":
			add(1, "bug")
		}
	}
	switch {
	case is.Comments == 0:
		add(2, "no discussion yet")
	case is.Comments <= 3:
		add(1, "little discussion")
	case is.Comments > 20:
		add(-2, "very long thread")
	case is.Comments > 8:
		add(-1, "long thread")
	}
	if is.Reactions > 0 {
		add(math.Min(float64(is.Reactions), 5)*0.5, "reactions show demand")
	}
	age := now.Sub(is.Updated)
	switch {
	case age < 90*24*time.Hour:
		add(1, "recent activity")
	case age > 365*24*time.Hour:
		add(-1, "stale for over a year")
	}
	if is.Stars >= 100 {
		add(math.Min(2, math.Log10(float64(is.Stars))-2), "repository reach")
	}
	if is.Claimed {
		add(-4, "someone already offered to take it")
	}
	if is.Declined {
		add(-5, "a maintainer called it intentional")
	}
	if is.ClosedPRs > 0 {
		add(-1.5*float64(is.ClosedPRs), "earlier PR attempts were closed")
	}
	is.Score = math.Round(s*10) / 10
}
