# Contributing to mongoscoop

Thank you for helping improve mongoscoop.

## Where to ask

- **Bug reports and feature requests:** open a public [GitHub Issue](https://github.com/Roaphy/mongoscoop/issues). Public triage is best effort.
- **Security vulnerabilities:** report privately through [SECURITY.md](SECURITY.md#reporting-a-vulnerability). Never put exploit details, passwords, tokens, keys, connection strings or customer data in a public issue.
- **Commercial or consulting support:** contact the maintainers through the repository. This is not a security disclosure path.
- **Roadmap:** see [GitHub Issues](https://github.com/Roaphy/mongoscoop/issues) and milestones.

## Issues

Before opening a new issue:

1. Search open and closed issues for the same symptom or request.
2. If an existing issue covers it, add new evidence or a use case as a comment.
3. Keep one problem or feature per issue and link related issues or pull requests.
4. Do not reopen a closed issue without new evidence. Do not describe an unmerged change as complete.
5. Do not include real credentials, tokens, private keys, internal hostnames or customer data in issues, logs or screenshots.

## Pull requests

1. Open or find an issue first. For a small documentation or typo fix, a short pull request is fine.
2. Branch from `main` and keep the change focused. Do not mix unrelated refactors with a fix.
3. Add or update tests for behaviour changes. Keep the read-only guard, authentication, TLS, secret handling and audit rules covered.
4. Run the local checks before opening the pull request:
   ```bash
   bash test/check.sh
   ```
   At minimum, run `gofmt`, `go vet ./...`, `go test ./...` and the JavaScript syntax check used by the project.
5. Commit with a clear message that follows [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/) and sign off with `git commit -s`, which certifies the Developer Certificate of Origin 1.1.
   Pull request titles follow the same Conventional Commits format (`type(scope): summary`); the Roaphy Gate checks the title.
6. Open a pull request that explains what changed, why and how it was tested. Link the issue it fixes.
7. Wait for required checks and approvals. Do not merge with failed required checks.
8. Keep the branch up to date with `main`. Use squash merge unless a maintainer asks for another allowed method.

## Continuous checks and the Roaphy Gate

- CI calls the shared Roaphy workflows from `Roaphy/.github`, pinned to a full 40-character commit SHA: `reusable-go.yml` (gofmt, go vet, go test -race, golangci-lint v2 with `.golangci.yml`, and govulncheck), `reusable-security.yml` (OpenSSF Scorecard, OSV-Scanner, and container/deployment Trivy scans), `go-security.yml` (RPM and DEB package Trivy scans), and `reusable-roaphy-gate.yml`.
- The Roaphy Gate checks required files, workflow pinning and permissions, tracked scratch files, README links and badges, and Conventional Commits pull request titles. It runs on pull requests and pushes to `main`. While the migrated checks settle on the Incubating tier, the Gate runs with `strict: false` until live runs pass on `main`.

## Ownership and review

- `.github/CODEOWNERS` is the source of truth for path ownership and reviewers.
- The `main` ruleset requires review, code owner approval of the latest reviewable push, resolved conversations and required checks. Do not disable repository protections to merge a change.
- Changes in security- or release-sensitive paths need focused review: `internal/mongosh/` (read-only guard), `internal/config/` (secret handling and recovery), `internal/web/` (authentication, sessions, TLS and browser rules), `deploy/kubernetes/`, `Dockerfile`, `.github/workflows/` and `packaging/`.
- Change reviewers through a pull request to `.github/CODEOWNERS`.

## DCO and attribution

- The copyright holder and maintainer are listed in [AUTHORS](AUTHORS). See [LICENSE](LICENSE) and [NOTICE](NOTICE) for license terms and notices.
- Sign off every commit with `git commit -s`. No DCO bot is configured; maintainers check sign-offs manually.
- Keep existing copyright and license notices. Do not add third-party code unless its license is compatible with Apache-2.0, and update `NOTICE` when required.
- AI assistants and tools are not copyright holders. Do not list an AI tool as a copyright owner in source headers, `NOTICE` or package metadata. If you use an AI assistant, you remain responsible for the change and its tests; keep co-author trailers accurate and never put credentials, customer data or private source data into a prompt or commit.
- Use clear, direct language in issues, docs and pull requests.

## License and contributions

- mongoscoop is licensed under the Apache License 2.0. See [LICENSE](LICENSE), [NOTICE](NOTICE) and [AUTHORS](AUTHORS).
- By contributing, you agree that your contribution is licensed under Apache-2.0 and that you have the right to submit it.
- Do not change the project license without owner approval. This is not legal advice.
