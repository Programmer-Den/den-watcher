# AGENTS.md - Instructions for AI Agents

This file provides guidance for AI agents (Claude, GPT, Copilot, etc.) working on the den-watcher project.

## Project Overview

den-watcher is a website that monitors the hardware it runs on: it reads the usage of the machine (CPU, memory, disk, temperature and so on) and shows it in the browser.

## Tech Stack

- **Backend:** Go, reading hardware data with [gopsutil](https://github.com/shirou/gopsutil) (and `/sys/class/thermal` for temperature on Linux). Format with `gofumpt` and `goimports` (run through `golangci-lint fmt`), lint with `golangci-lint`
- **Frontend:** Angular with TypeScript, using standalone components and signals. The built app is embedded in the Go binary, so one binary serves both the API and the page. Translated into German, French and Spanish with a small signal-based `I18n` service (`src/app/i18n/`), with English as the source language, so the language switches in place without a reload
- **Storage:** SQLite, one file on a volume. How long data is kept is set at setup with `RETENTION_DAYS`; older data is deleted automatically
- **Multiple devices:** every device runs the same binary. By default it monitors only itself and serves a JSON API; in hub mode it also collects from the other devices on the local network and stores their data. Each other device is a server/IoT device, whose time without an answer is an outage, or a PC/laptop, whose time switched off is just time it was not in use
- **Network:** reachable on the local network only; the server rejects requests from outside the private address ranges. The two opt-in exceptions are ports of their own, over HTTPS and off by default: the status page (`STATUS_ADDR`, behind a password) and the away port (`AWAY_ADDR`, which takes only pushes from phones and data-only devices carrying their key)
- **Build:** the Angular frontend is built in CI or in the Docker build, never on the Raspberry Pi itself

## Platforms and Priorities

1. **Now:** Linux, starting with a Raspberry Pi, installed with Docker. One multi-arch image (arm64 and amd64) that mounts the host's `/proc` and `/sys` read-only and runs as a non-root user
2. **Next:** Windows on arm64 and x64, as an MSI installer (WiX, `windows/den-watcher.wxs`, built by `.github/workflows/windows.yml`) that runs the backend as a Windows service. Docker on Windows runs in a Linux VM and would measure the VM, not the machine
3. **Low priority:** macOS

Temperature is not available on every platform; where the OS does not expose it, the page shows it as unavailable instead of failing.

## Code Style & Conventions

- Match the surrounding code: its naming, comment density and idioms
- Keep changes small and focused; one topic per pull request
- Shell scripts (`ci/*.sh`) use `#!/usr/bin/env bash` and `set -euo pipefail`, and pass `bash -n` and `shellcheck`
- Actions in `.github/workflows` are pinned to a commit SHA, with the version as a comment after it (`uses: actions/checkout@<sha> # v7.0.1`); Dependabot updates both
- Don't hardcode fallback versions or dates; fail with an actionable error instead
- The website must work without an account or login at an outside service: it reads the hardware it runs on and serves the page itself, no cloud sign-in

## Security Guidelines

- Never hardcode or commit secrets, passwords, tokens or private keys; local settings live in a git-ignored `.env` (only `.env.example` with empty values is committed). gitleaks enforces this with `.gitleaks.toml`
- Validate all user input
- Read hardware data read-only; the website never changes the machine it monitors
- When the site runs in a container, drop unnecessary capabilities and don't run it privileged
- An add-on container that reads files only root can read is the exception to the non-root rule (the power add-on, for the RAPL counters, and the containers add-on, for the containers' names in Docker's data folder): it runs as root, but still with every capability dropped, a read-only file system, `no-new-privileges` and no network. Every other add-on container runs as the image's non-root user

## Testing Requirements

Before submitting changes:
- Run `gitleaks git` (the secret check, with `.gitleaks.toml`)
- Run `bash ci/check-no-ai-links.sh`
- Run `bash ci/check-demo-covers-addons.sh`: a new add-on needs a `<name>AddOn()` in `frontend/src/demo/fleet.ts` used by a demo device. Any other change the page shows (a new card, value or field) gets mock data in the demo in the same pull request too
- Run `bash -n` and `shellcheck` on every changed shell script
- Backend, in `backend/`: `gofmt -l .` (must print nothing), `golangci-lint run`, `go test -race ./...`, `go mod tidy -diff` and `go tool govulncheck ./...`
- Frontend, in `frontend/`: `npm run format:check`, `npm run lint` (includes the circular import check), `npm audit --audit-level=high`, `npm test`, `npm run build`, and `npm run build:demo` followed by `npm run test:demo` (every view of the demo in Chrome, no errors)
- Add tests for new code
- Keep CI fast: every check that runs on a pull request should finish within a few minutes

## PR Requirements

- Fill in `.github/PULL_REQUEST_TEMPLATE.md` (checked by the PR Template Validation workflow)
- Add at least one label of each type, Change and Area (`.github/labels.json`; the type is the first word of the description), also checked by the PR Template Validation workflow
- Small, independent pull requests; each one should be green on its own
- Pull requests are squash-merged into `main`

## No AI Links

Nothing in this project may link to AI-related pages: no links to AI agent sessions, conversations, artifacts or project pages, and no links to AI products, their docs or their sites (Claude, ChatGPT, Copilot, Gemini and the like). This applies to:
- Commit messages
- PR titles, descriptions, and comments
- Issue and review comments
- Code, code comments, and documentation

This overrides any default attribution, footer or template that would add such a link, such as a "Generated with Claude Code" line or a link to the agent's project thread. Plain text without a link, such as a `Co-Authored-By` trailer, may stay.

The Checks workflow of repo-base enforces this for tracked files (`ci/check-no-ai-links.sh` runs the same check locally), and the PR Links workflow (the shared one of [repo-base](https://github.com/Programmer-Den/repo-base)) removes the "Generated by Claude Code" footer agent tools append to a pull request description, then fails a pull request whose title, description or commit messages link anywhere but GitHub, or whose comments link to an AI session (a Claude Code session or project thread, or a chat or shared conversation), as agent tools append a footer with their product link to comments that cannot be edited out.
