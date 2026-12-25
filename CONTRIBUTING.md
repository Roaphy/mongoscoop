# Contributing to mongoscoop

Thank you for helping improve mongoscoop. mongoscoop is a self-hosted team/company tool for MongoDB exports with role-based accounts and groups, a tamper-evident audit trail, a read-only script guard, and deterministic Shape query synthesis. By taking part, you agree to follow [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

## Where to ask

- **Bug reports and feature requests:** open a public [GitHub Issue](https://github.com/Roaphy/mongoscoop/issues). Community triage is public and best effort.
- **Security vulnerabilities:** report privately through [SECURITY.md](SECURITY.md#reporting-a-vulnerability). Never put exploit details, passwords, tokens, keys, connection strings or customer data in a public issue.
- **Installation, upgrade, Kubernetes, TLS hardening, custom integrations or SLA support:** see [Support & Consulting](README.md#support--consulting) in README.md. Email `ahmedhabeeb556@gmail.com` with the subject `[MongoScoop Support]`. This is a paid/consulting channel, separate from community issue triage and from security disclosure.

## Issue deduplication rule

Before opening a new issue:

1. Search all open and closed issues for the same symptom or request.
2. If an existing issue covers it, add a comment with new evidence or a use case instead of opening a duplicate.
3. Keep one problem or one feature per issue. Link related issues and pull requests.
4. Do not reopen a closed issue without new evidence. Do not describe an open issue or an unmerged pull request as complete.
5. Do not include real credentials, tokens, private keys, internal hostnames or customer data in issues, logs or screenshots.

## Release waves and open issues

Work is tracked in GitHub Issues and grouped by GitHub milestones (the release waves). The list below was verified on 2026-12-25 and is a snapshot; the GitHub issue tracker is the source of truth.

| Wave | Open issues |
| --- | --- |
| Phase 2: Automation and integrations | [#16 JSON and JSON Lines export format](https://github.com/Roaphy/mongoscoop/issues/16), [#18 email delivery of exports](https://github.com/Roaphy/mongoscoop/issues/18), [#19 REST API with tokens for automation](https://github.com/Roaphy/mongoscoop/issues/19) |
| Phase 3: Enterprise and compliance | [#21 LDAP and Active Directory sign-in](https://github.com/Roaphy/mongoscoop/issues/21), [#23 SSO with OIDC sign-in](https://github.com/Roaphy/mongoscoop/issues/23), [#24 data masking and PII redaction](https://github.com/Roaphy/mongoscoop/issues/24) |
| Phase 4: Differentiators | [#25 export to cloud storage (S3)](https://github.com/Roaphy/mongoscoop/issues/25), [#28 script versioning and history](https://github.com/Roaphy/mongoscoop/issues/28) |

Phase 1: Production readiness currently has no open issues. Issues `#16`, `#18`, `#19`, `#21`, `#23`, `#24`, `#25` and `#28` are open and are not part of release 3.2.2. Do not add roadmap claims for features until their implementation is merged.

## Pull request workflow

1. Open or find the issue first. For a small documentation or typo fix, a short PR is fine.
2. Branch from `main` and keep the change focused. Do not mix unrelated refactors with a fix.
3. Add or update tests for behaviour changes. Keep the read-only guard, authentication, TLS, secret sealing and audit rules covered.
4. Run the local checks before opening the PR:
   ```bash
   bash test/check.sh
   ```
   At minimum, run `gofmt`, `go vet ./...`, `go test ./...` and the JavaScript syntax check used by the project.
5. Commit with a clear message. Use `git commit -s` to add the Developer Certificate of Origin sign-off line.
6. Open a pull request that explains what changed and why. Link the issue it fixes.
7. Wait for all required checks and approvals. Do not merge a pull request with failed required checks.
8. Keep the branch up to date with `main`; a new commit dismisses stale approvals. Merge with squash merge unless the maintainer asks for another allowed method.

## Path ownership and reviewers

- `.github/CODEOWNERS` is the source of truth for path ownership. It currently lists `* @Habeeb556`.
- The active ruleset requires two approvals, a code owner review, approval of the most recent reviewable push, resolution of every review conversation and all required checks. It has no bypass actors.
- Changes in security- or release-sensitive paths need focused review: `internal/mongosh/` (read-only guard), `internal/config/` (secret sealing and recovery), `internal/web/` (authentication, sessions, TLS and browser rules), `deploy/kubernetes/`, `Dockerfile`, `.github/workflows/` and `packaging/`.
- Add or change reviewers through a pull request to `.github/CODEOWNERS`. Do not disable the ruleset to merge a change.

## DCO and attribution

- Sign off every commit with `git commit -s`. The sign-off certifies the Developer Certificate of Origin 1.1: you have the right to submit the work under the project license. No DCO bot is configured at present; maintainers check this manually.
- Keep existing copyright and license notices. Do not add third-party code unless its license is compatible with Apache-2.0, and update `NOTICE` when required.
- If you use an AI assistant, you remain responsible for the change and for its tests. Keep `Co-Authored-By` trailers accurate, and never put credentials, customer data or private source data into a prompt or commit.
- AI assistants and tools are not copyright holders. The relicensing audit recorded Freebuff as an AI assistant/tool in 24 `Co-authored-by` trailers; do not list Freebuff or any other AI tool as a copyright owner in source headers, `NOTICE`, or package metadata.
- Use clear, direct language in issues, docs and PRs. Write in English unless a maintainer asks otherwise.

## License and contributions

- mongoscoop is licensed under Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
- Releases through `v3.2.2` were published under the MIT License and remain available under MIT.
- By contributing, you agree that your contribution is licensed under Apache-2.0 and that you have the right to submit it.
- Do not change the project license without owner approval. Before any future license change, maintainers must audit contributors and record the required copyright and consent checks in a dedicated pull request. This is not legal advice.
