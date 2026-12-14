# Changelog

## 0.2.1 - 2026-12-14

- a fix announced in the issue body ("I'll send a PR") counts as a claim
- "I can take this" and similar phrasings count as a claim
- Go toolchain 1.26.12 (GO-2026-7052 in `net/http`)

## 0.2.0 - 2026-11-28

- read the last 10 comments of each issue
- issues where someone already offered to take them are penalised (-4)
- issues where someone with project history called the behaviour intentional are penalised (-5)

## 0.1.0 - 2026-11-27

First release.

- batched GraphQL queries over several repositories and labels
- on-disk response cache, request spacing, Retry-After and reset-time handling
- scoring of unassigned issues with no open or merged pull request, with the reasons recorded
- issues in threads of more than 20 comments are penalised harder
