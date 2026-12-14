package scout

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	repoRe  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)
	labelRe = regexp.MustCompile(`^[^\x00-\x1f"\\]{1,50}$`)
)

// values are interpolated into the query text, so reject anything unusual
func ValidateRepo(s string) error {
	if !repoRe.MatchString(s) {
		return fmt.Errorf("invalid repository %q, want owner/name", s)
	}
	return nil
}

func ValidateLabel(s string) error {
	if !labelRe.MatchString(s) {
		return fmt.Errorf("invalid label %q", s)
	}
	return nil
}

const issueFields = `nodes {
  number title body url createdAt updatedAt
  comments(last: 10) { totalCount nodes { body authorAssociation } }
  reactions { totalCount }
  assignees { totalCount }
  labels(first: 10) { nodes { name } }
  timelineItems(first: 20, itemTypes: [CROSS_REFERENCED_EVENT, CONNECTED_EVENT]) {
    nodes {
      __typename
      ... on CrossReferencedEvent { source { __typename ... on PullRequest { state } } }
      ... on ConnectedEvent { subject { __typename ... on PullRequest { state } } }
    }
  }
}`

// one alias per repo and label: multi-label filters have no clear AND/OR meaning
func BuildQuery(repos, labels []string, perLabel int) string {
	var b strings.Builder
	b.WriteString("query {\n")
	for i, r := range repos {
		owner, name, _ := strings.Cut(r, "/")
		for j, l := range labels {
			fmt.Fprintf(&b, "  a%dl%d: repository(owner: %s, name: %s) {\n", i, j, strconv.Quote(owner), strconv.Quote(name))
			b.WriteString("    nameWithOwner stargazerCount isArchived isFork\n")
			fmt.Fprintf(&b, "    issues(first: %d, states: OPEN, labels: [%s], orderBy: {field: UPDATED_AT, direction: DESC}) {\n", perLabel, strconv.Quote(l))
			b.WriteString(indent(issueFields, "      "))
			b.WriteString("\n    }\n  }\n")
		}
	}
	b.WriteString("  rateLimit { cost remaining resetAt }\n}\n")
	return b.String()
}

func indent(s, p string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = p + l
	}
	return strings.Join(lines, "\n")
}
