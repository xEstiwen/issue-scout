# Changelog

## 0.1.0 - 2026-11-27

First release.

- batched GraphQL queries over several repositories and labels
- on-disk response cache, request spacing, Retry-After and reset-time handling
- scoring of unassigned issues with no open or merged pull request, with the reasons recorded
- issues in threads of more than 20 comments are penalised harder
