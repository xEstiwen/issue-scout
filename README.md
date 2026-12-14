# scout

Find open-source issues that are realistic to pick up.

`scout` looks at a list of repositories and ranks open issues that are unassigned and have no pull request attached, so you do not spend an evening on something that someone else is already fixing.

```
$ scout -repos "getsops/sops,FiloSottile/age" -min-score 4
SCORE  REPO          ISSUE  COMMENTS  TITLE
6.5    getsops/sops  #1414  0         sops 3.8.1 (latest) encrypted files are not working in kubernetes clu…
5.0    getsops/sops  #438   0         Implement support for JSON Pointer (RFC 6901) in "sops --set"
4.5    getsops/sops  #442   2         'updatekeys' unnecessarily reencrypts the data key with all master ke…
```

## Useful if you

- want to contribute to a project but keep landing on issues that already have a pull request
- need a repeatable way to shortlist issues across a set of repositories
- ran into GitHub's secondary rate limit while searching issue by issue

## Intent

`scout` narrows a list down, it does not choose for you. It only reads, it never comments, assigns or opens anything, and it will not tell you whether an issue is a good idea.

## Why it exists

Searching GitHub issue by issue through the search API trips the secondary rate limit quickly. Popular `help wanted` issues also tend to collect several competing pull requests within days. `scout` addresses both:

- one GraphQL request covers several repositories and labels, and returns the linked pull requests of every issue in the same response
- requests are spaced, `Retry-After` and the rate-limit reset time are honoured, and a wait longer than `-max-wait` is reported instead of silently blocking
- responses are cached on disk, so a second run costs nothing

## What counts as a candidate

An issue is dropped when it has an assignee or a linked pull request that is open or merged. Everything else is scored:

| Signal | Points |
|---|---|
| label `good first issue` / `help wanted` / `bug` | +3 / +2 / +1 |
| no comments / up to 3 comments / more than 8 / more than 20 | +2 / +1 / -1 / -2 |
| reactions (capped at 5) | +0.5 each |
| updated in the last 90 days / over a year ago | +1 / -1 |
| repository with 1k / 10k+ stars | +1 / +2 |
| each earlier pull request that was closed unmerged | -1.5 |
| a comment offers to take the issue, or the issue says a fix is on the way | -4 |
| someone with project history calls it intentional | -5 |

The score is a way to sort, not a verdict. Read the issue before committing to it, and reproduce it first. Every result carries the reasons behind its score in the JSON output.

## Build

```bash
git clone https://github.com/xEstiwen/issue-scout.git
cd issue-scout
go build -o scout ./cmd/scout
```

A token is read from `GITHUB_TOKEN`, `GH_TOKEN`, or `gh auth token`. Public data only, no scopes are needed.

## Usage

```bash
scout -repos "owner/name,owner/other"
scout -f repos.txt -format json
scout -f repos.txt -labels "good first issue,documentation" -min-score 5
```

`repos.txt` holds one `owner/name` per line; `#` starts a comment.

| Flag | Default | |
|---|---|---|
| `-repos`, `-f` | | repositories, comma separated or from a file |
| `-labels` | `good first issue,help wanted,bug` | an issue needs at least one |
| `-min-score` | `3` | hide anything below |
| `-limit` | `25` | rows to print, `0` for all |
| `-format` | `table` | `table` or `json` |
| `-batch` | `3` | repositories per request |
| `-interval` | `1s` | minimum time between requests |
| `-max-wait` | `5m` | longest rate-limit pause to sit through |
| `-cache-dir`, `-ttl` | user cache dir, `6h` | set `-cache-dir ""` to disable |

## Limits

- Comments are read with simple phrase matching. "I'll take this" or "happy to send a PR" marks an issue as claimed, and "intentional" or "by design" from someone with a history in the project (owner, member, collaborator or contributor) marks it as declined. GitHub reports some maintainers only as contributors, so the contributor level is included. Both are hints, read the thread.
- A pull request is only detected when it references the issue (closing keyword, mention, or manual link). A fix that never mentions the issue is invisible.
- Only the first 30 issues per repository and label are fetched, newest activity first.
- Scoring reflects my own preferences and is easy to change in `internal/scout/issue.go`.

## Development

```bash
go test ./...
golangci-lint run
```

## Contributing

Bug reports and pull requests are welcome. For anything bigger than a fix, open an issue first so we can agree on the direction. Run `go test ./...` and `golangci-lint run` before sending a change, and add a test for the behaviour you touched.

## License

MIT
