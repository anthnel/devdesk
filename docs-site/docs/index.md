# DevDesk

A terminal-based DevSecOps workstation built with Go and [Bubble Tea](https://github.com/charmbracelet/bubbletea). DevDesk centralizes the tools a developer needs daily — GitLab or GitHub, Docker, security scanning, and system monitoring — in a single keyboard-driven TUI.

| | |
|---|---|
| **Dashboard** | Forge stats, Docker usage, OCI images, tool availability, service health |
| **Forge Explorer** | Browse and clone GitLab or GitHub, one backend per context |
| **Workspaces** | Local repositories with branch, status, last scan at a glance |
| **Security** | Trivy (CVE, secrets, licenses, misconfig) and Gitleaks scans |
| **Containers & OCI** | Manage running containers, browse and scan images ([Containers](reference/containers.md)) |
| **Local Kubernetes clusters** | Create, stop, start and delete local clusters ([Clusters](reference/clusters.md)) |
| **Git view** | Commits, branches, changes and stash of a repository ([Git view](reference/git-graph.md)) |
| **Agent usage** | Claude Code sessions, tokens and estimated cost ([Agent usage](reference/agent-usage.md)) |
| **Network Diagnostics** | DNS, ICMP, traceroute, TCP/HTTP/TLS checks, live port monitor, unprivileged local port forwarding |

## Where to start

This site follows the [Diátaxis](https://diataxis.fr/) documentation framework: each section answers a different kind of question.

| Section | Answers | Start here if… |
|---|---|---|
| [Tutorial](tutorial/first-session.md) | "Show me, step by step" | You've never run DevDesk before |
| [How-to guides](how-to/install.md) | "How do I do *this specific thing*?" | You know DevDesk and need to accomplish a task |
| [Reference](reference/commands.md) | "What's the exact name/value/key?" | You need to look something up |
| [Explanation](explanation/index.md) | "Why does it work this way?" | You want to understand the design, or you're contributing code |

## Requirements

- Go 1.27.3+ (to build from source)
- git 2.32 or later — cloning, workspace status and sync run the `git` binary (the token and low-speed limits travel through `GIT_CONFIG_COUNT`, which older git ignores silently)
- A terminal with [Nerd Font](https://www.nerdfonts.com/) support — icons are used throughout the UI
- Optional, feature degrades gracefully if absent: [Trivy](https://trivy.dev/), [Gitleaks](https://github.com/gitleaks/gitleaks), Docker or Podman

## Source

DevDesk is developed at [github.com/anthnel/devdesk](https://github.com/anthnel/devdesk). Issues and pull requests are welcome — see [Contributing](contributing.md).
