# Keybindings

DevDesk's keyboard vocabulary has one rule at its core: **no bare letter is
navigation.** Arrow keys and `Tab`/`Shift+Tab` navigate; a lowercase letter
is always a local filter or toggle, an uppercase letter is always a
resource action, and there are no vim-style `hjkl` aliases.

## Navigation

| Key | Action |
|---|---|
| `↑` / `↓` | Move up/down in a list or table |
| `PageUp` / `PageDown` | Scroll by page |
| `Home` / `End` | Go to top / bottom |
| `Tab` / `Shift+Tab` | Move between breadcrumb tabs |
| `←` | Go back to the parent level (drill up) |
| `→` | Enter the selected group/directory (drill down) |
| `Enter` | Select / confirm (in selection mode) |
| `Esc` | Go back to the parent level, or cancel/close a modal |

## Resource actions — uppercase, same meaning everywhere

| Key | Action | Key | Action |
|---|---|---|---|
| `N` | Create | `E` | Edit |
| `D` | Delete | `M` | Rename (*mv*) |
| `S` | Scan | `A` | Scan all |
| `F` | Sync / refresh (*fetch*) | `C` | Clone selector |
| `T` | Terminal | `O` | Open in IDE |
| `W` | Open in browser (in `:about`, the online help) | `L` | Logs |
| `V` | Pager | `K` | Stop / kill |
| `P` | Prune | `B` | Registry browser |
| `G` | Pull (*get*) | `U` | Login / logout |
| `X` | Exclude | `R` | MR · PR |
| `I` | Issues | `Y` | Copy (path, content, MCP connect command) |
| `H` | Open network diagnostics on this target; in Network Diagnostics, trace the path to it | `J` | Jump to the related resource — a container's image, in the OCI view; from the OCI Images and Volumes tabs, the containers of the image or the volume; in Workspaces, the git view of the repository ([Git view](git-graph.md)) |

`Q` is the only free letter left. `Z` is Publish: the [git view](git-graph.md#pushing) pushes the current branch with it.

`N` on the OCI Images tab asks first: **Run container** opens the launch form,
**Add tag** gives the image another name (a reference such as `web:dev`, the
same as `docker tag`), and Cancel or `esc` does nothing. Run container has the
focus, so `N` then `enter` opens the launch form as `N` alone used to. A name
another image already carries asks for a confirmation (Cancel by default)
before it moves.

Three declared exceptions to "uppercase for actions": `o` (open the resolved
CI pipeline, security/results/CI tab only), `ctrl+y` (copy the `docker run`
command, OCI launch form) and `ctrl+o` (write a fix to disk, security
results) — narrow enough that reserving a global uppercase for any of them
would cost more than it buys. `ctrl+o` is the one binding that changes a
file, so it always opens a confirmation that defaults to No.

## Security results — Remediation and fixes

| Key | Where | Action |
|---|---|---|
| `S` | Remediation tab | Scan the candidate base images |
| `space` | Remediation tab | Choose the candidate under the cursor for its stage |
| `enter` | Remediation tab | Open the diff in the viewer |
| `ctrl+o` | Remediation tab | Write the chosen base images into the Dockerfiles |
| `ctrl+o` | Misconfigurations tab | Write the built-in fix for the selected finding, then re-scan to verify it |

See [Remediation](../explanation/scanning.md#remediation).

## Network Diagnostics — Forward tab

| Key | Action |
|---|---|
| `N` | Open a new forward — a TCP redirection, or a named HTTP route |
| `space` | Pause the selected forward, or resume a paused or unbound one |
| `K` | Delete the selected forward, after a confirmation |
| `←` / `→` | Change the `Type` field (`TCP` / `HTTP`) in the form |
| `/` | Search by port or target |
| `.` | Cycle the sort column |

`space` is Pause/Resume — a control, not a new capital — and `K` greys out
when there is nothing selected to delete.

## Network Diagnostics — Diagnostics tab

| Key | Where | Action |
|---|---|---|
| `↑` `↓` | Form | Move between the fields (Target, Port, DNS Server) and the two buttons, **Run Diagnostics** and **Trace Path** |
| `enter` | A text field or Run Diagnostics | Run the checks |
| `enter` | Trace Path button | Trace the path to the target, in the `Network › Path › <target>` level |
| `esc` | Trace level, while it runs | Cancel the trace and keep the hops already seen |
| `enter` | Trace level, ready or done | Start the trace, or trace again |
| `ctrl+o` | Trace level | Choose where the trace starts (this machine or a running container); choosing starts nothing |
| `H` | Diagnostics results, Local route row | Open the trace level on the target, ready to start; nothing is sent until `enter` |
| `esc` | Trace level, once it is done or before it started | Back to the form or the results it was opened from, with everything kept |
| `↑` `↓` `PageUp` `PageDown` `Home` `End` | Trace level | Move in the hop table |
| `Tab` | Anywhere in net, except while the filter bar is being edited or the trace level's source selector is open | Switch tab |

`enter` on a text field always runs the diagnostics; only the Trace Path
button traces. In the trace level, every other key is ignored. `H` is greyed out, with the
reason in the footer, on a platform that cannot trace or a target the trace
refuses.

The Target must be a host name or an IPv4 address, with no port. An empty,
invalid, `host:port` or IPv6 target is refused: the field is underlined and the
footer gives the reason. Port and DNS Server
do not apply to a trace: if either is filled, the footer says it is ignored.
The button is greyed out on a platform that cannot trace (macOS, Windows,
WSL1), and the footer gives the reason.

## Lowercase — local filters and toggles, view by view

Lowercase letters never modify anything; they're local and can repeat
across views. Examples: `r`/`p`/`s`/`u`/`t`/`z` in [Containers](containers.md) are
state filters (`u`: unhealthy), `space` marks rows there for `K` and `D`, and `g` there groups the containers by Compose project (a second `g` gives back the previous order); `c`/`h`/`m`/`l` in Security are cumulative severity filters, and `p` on the Misconfigurations tab hides the Kubernetes findings that the profile in `scan.pss_profile` does not require (greyed while that setting is `all`) and `g` on the CVE and Misconfigurations tabs groups the list by fix, one row per cause (a package, or a file and a rule), and back (a display toggle: the findings table, its filter and its search stay as they are);
`t`/`u`/`l`/`e`/`n`/`z` in Network Diagnostics filter protocol/state (Ports tab); `u`/`d`/`z` on the Images tab of OCI Resources show the unused and the dangling images (cumulative) and reset them, and `m` on the Layers level of an image (`→` on an image) reveals the masked values of its instructions and masks them again, while `enter` there opens the inspect of the image in the viewer (its environment values masked, `m` in the viewer reveals them); `g` in
Workspaces opens fuzzy-find navigation (jump to any directory under the
workspaces root by typing part of its path; `tab` in the prompt switches
between fuzzy and exact matching; the forge explorer has the same prompt), the same letter the document
viewer uses for its own, unrelated "go to line" prompt. Each view declares
its own set — see `internal/ui/keymap` for the full, per-view list.

## Global

| Key | Action |
|---|---|
| `ctrl+p` | Open the command palette — from anywhere, including inside a focused field |
| `:` | Open the command palette too, except while editing a text field |
| `/` | Search / filter |
| `?` | Open help |
| `q` | Quit view/app |
| `ctrl+r` | Refresh — nothing else |

Three `Ctrl` combinations work everywhere: `ctrl+c` (SIGINT),
`ctrl+r` (refresh), `ctrl+p` (command palette). The only others are `ctrl+y`
and `ctrl+o`, in the few views named above. Most other `Ctrl` letters are
already claimed by the terminal, `screen`, or `tmux` (`ctrl+a`, `ctrl+b`,
flow control on `ctrl+s`/`ctrl+q`, and `ctrl+i`/`m`/`j`/`h` are literally
Tab/Enter/LF/Backspace), so each new one would be reclaiming ground `Shift`
already gives for free.

## Forms

| Key | Role |
|---|---|
| `↑` / `↓` | Move between fields |
| `←` / `→` | Cycle a closed-set field's value |
| `Space` | Toggle a checkbox |
| `Enter` | Confirm the focused button / action |
| `Esc` | Cancel / close |

`Tab`/`Shift+Tab` is reserved for switching tabs and never moves focus
between form fields.

## Document viewer

Opened from another view (a file in Workspaces, a log in Containers);
`Esc` returns to where it was opened from.

| Key | Action |
|---|---|
| `f` | Toggle the document's derived view (tree for JSON/XML, rendered form for Markdown) |
| `c` | Syntax coloring on/off |
| `w` | Soft wrap |
| `v` | Cycle the minimum log level shown (logs only) |
| `/` | Search — filters **and** highlights matches |
| `s` | Case-sensitive search toggle |
| `n` | Line numbers, from the document's own numbering |
| `g` | Go to a line (prompts for a number) |
| `d` | [Diff in two columns](git-graph.md#two-columns) (diffs only) |
| `ctrl+r` / `F` | Reload once / follow (tail) |
| `V` | Open in the system pager (container logs only) |
| `Y` | Copy the document's content to the clipboard |
| `O` | Open the file in the configured IDE (files only) |
