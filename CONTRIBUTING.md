# Contributing to mongoscoop

Thank you for helping improve mongoscoop. mongoscoop is a self-hosted team/company tool for MongoDB exports with role-based accounts and groups, a tamper-evident audit trail, a read-only script guard, and deterministic Shape query synthesis. By taking part, you agree to follow [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

## Where to ask

- **Bug reports and feature requests:** open a public [GitHub Issue](https://github.com/Roaphy/mongoscoop/issues). Community triage is public and best effort.
- **Security vulnerabilities:** report privately through [SECURITY.md](SECURITY.md#reporting-a-vulnerability). Never put exploit details, passwords, tokens, keys, connection strings or customer data in a public issue.
- **Installation, upgrade, Kubernetes, TLS hardening, custom integrations or SLA support:** see [Support](README.md#support). This is a separate paid/consulting channel, not a security disclosure path.
- **Roadmap and issues:** see [GitHub Issues](https://github.com/Roaphy/mongoscoop/issues) and milestones. The issue tracker is the source of truth.

## Issue deduplication rule

Before opening a new issue:

1. Search all open and closed issues for the same symptom or request.
2. If an existing issue covers it, add a comment with new evidence or a use case instead of opening a duplicate.
3. Keep one problem or one feature per issue. Link related issues and pull requests.
4. Do not reopen a closed issue without new evidence. Do not describe an open issue or an unmerged pull request as complete.
5. Do not include real credentials, tokens, private keys, internal hostnames or customer data in issues, logs or screenshots.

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

- The copyright holder and maintainer is Ahmed Habeeb ([@Habeeb556](https://github.com/Habeeb556)). See [AUTHORS](AUTHORS), [LICENSE](LICENSE) and [NOTICE](NOTICE).
- Sign off every commit with `git commit -s`. The sign-off certifies the Developer Certificate of Origin 1.1: you have the right to submit the work under the project license. No DCO bot is configured at present; maintainers check this manually.
- Keep existing copyright and license notices. Do not add third-party code unless its license is compatible with Apache-2.0, and update `NOTICE` when required.
- If you use an AI assistant, you remain responsible for the change and for its tests. Keep `Co-Authored-By` trailers accurate, and never put credentials, customer data or private source data into a prompt or commit.
- AI assistants and tools are not copyright holders. Do not list an AI tool as a copyright owner in source headers, `NOTICE` or package metadata.
- Use clear, direct language in issues, docs and PRs. Write in English unless a maintainer asks otherwise.

## License and contributions

- mongoscoop is licensed under Apache License 2.0, Copyright 2026 Ahmed Habeeb. See [LICENSE](LICENSE), [NOTICE](NOTICE) and [AUTHORS](AUTHORS).
- Releases through `v3.2.2` were published under the MIT License and remain available under MIT.
- By contributing, you agree that your contribution is licensed under Apache-2.0 and that you have the right to submit it.
- Do not change the project license without owner approval. This is not legal advice.
