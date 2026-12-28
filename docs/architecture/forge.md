# The forge abstraction, its vocabulary, and the explorer clone

> DevDesk architecture notes. Referenced from `.claude/CLAUDE.md`;
> read this file when working on the code it describes.

## The forge abstraction — `internal/forge`

What DevDesk asks of a code-hosting platform, so a context can target GitLab or
GitHub — exactly one, never two (§3.6). `internal/forge/gitlab` is the only
package that knows go-gitlab exists, `internal/forge/github` the only one that
knows go-github, and `internal/forge/session` the only one that knows both
exist.

Five decisions hold it together, each forced by what the code consumes:

| | |
|---|---|
| **Identity is opaque, the path is not** | `ID` addresses an object with the backend and means nothing outside — GitLab needs a number for `ParentID`, GitHub addresses by owner. `Path` is what the clone URL, the display and GitLab's renamed-path deletion are built from. The type is a string so arithmetic on it cannot be written; only the backend reads it back |
| **A namespace and a repository are different types** | only a namespace has children, only a repository has a CI status and a scheduled deletion. "Drill into a repository" is unexpressible rather than forbidden by review |
| **Decoration is an option** (`BrowseOptions.Decorated`) | the role and CI status cost two requests **per repository** on GitLab. The explorer asks; the clone's walk does not, which is what keeps a two-hundred-repository group from costing 400 calls for a badge nobody reads |
| **`Shape` is declared, never sniffed** | nesting depth, the visibility set, whether a delete can be permanent. `CanNestUnder` reads the "unbounded" sentinel in one place — the obvious comparison refuses the *root* namespace on GitHub, where the maximum is 1 |
| **`DashboardStats` counters are `*int`** | five independent requests, any of which fails on its own. `nil` means nobody looked (D52) |

Two properties come with the seam: **the backend paginates** and no caller ever
sees a page (D34), and **every call takes a context**, which is what the clone's
cancellable discovery needs and `context.Background()` everywhere prevented.

`CurrentUser` is **memoised** on the backend. Every decorated listing needs the
caller's id for its role lookups, and asking the host each time would add a
request per listing that the pre-abstraction code did not make — it took the id
from a session the view was already holding. Who a token belongs to does not
change for the life of a session.

**A decoration that fails does not fail the listing; a listing that fails is
never an empty list.** Both directions have a test. It is one rule seen from two
sides: a column short beats an empty explorer, and an empty explorer must never
mean "this group contains nothing".

**`internal/forge/session` opens sessions, and it is the one place that knows
both backends exist.** `internal/forge` must not import an implementation and a
backend must not import its sibling, so something above both has to choose:
`session.Backend(forgeType, url, token)` is that switch, and an unknown type
falls through to GitLab — `applyDefaults` has already normalised the value, and
the one backend that has always existed beats an error nothing can act on.

The credential store is **not** forge-shaped: `Storage` is keyed on a URL and
knows nothing else, so loading and forgetting a token are the same code either
way. Only opening a session differs, and only in which constructor it calls —
which also means a context that switches platform without changing host finds
the token it already had, and that is right, because it is the same host asking.

**GitHub refuses what it cannot express, rather than doing something
adjacent.** There is no REST endpoint for creating or deleting an organisation
— both come back as errors naming the reason, where the tempting alternative
would be creating a repository under the user's own account and calling it an
organisation. A permanent delete is refused for the same reason: GitHub deletes
at once, so honouring the flag would report a distinction the platform does not
make, and `Shape.PermanentDelete` is false so the checkbox is never offered.

**An initial commit is one commit, and that is why it is four calls.**
`Repositories.CreateFile` in a loop makes one commit per file, so a three-file
template would arrive as three — and each would need the SHA the last returned,
which is a chain rather than a batch. The git data API takes it at once: a blob
per file, one tree, a commit with **no parent**, then the ref. No parent is what
makes it *initial*; on a repository that already has one the ref creation fails,
which is the honest outcome — this is not a way to overwrite history.

**Content is bytes, and always base64 on the wire.** `FileChange.Content` is a
`[]byte` with an `Executable` flag, on both backends: a template may carry a
binary (a Gradle wrapper jar) that a UTF-8 string would corrupt, and a wrapper
script (`mvnw`) that must keep its execute bit. GitHub sends the blob as
`base64` and the tree entry as `100755`; GitLab sends `encoding: base64` and
`execute_filemode`. GitLab documents that flag as considered for `update`
only, so on a `create` it may be ignored by some versions — unverified against
a live instance, to be checked before relying on it.

Three smaller decisions worth knowing:

- **The user's own account is the first root namespace, and leaving it out was
  a bug.** The reasoning that excluded it — "a personal namespace cannot be
  created or deleted, so half the actions would refuse the row" — is wrong on
  its own terms: *no* GitHub organisation can be created or deleted through the
  API either, so the personal account is not less capable but **more**. It is
  the one namespace where a repository can be created and deleted. The cost was
  the common case: a personal account belongs to no organisation, so the
  explorer opened empty on the account shape most people have. Its `ID` is the
  **empty string** — the interface's own word for "the user's own namespace",
  and what `Repositories.Create` takes for its `org` argument; the login would
  404, because GitHub refuses to treat a user as an organisation. Its children
  come from `/user/repos` with `Affiliation: owner`, without which the list also
  carries every repository the user collaborates on — which belongs under
  whoever owns it, and would appear twice in a tree that shows both.
- **`visibilityOf` reads `Visibility` before `Private`.** The first is what
  Enterprise fills with `internal`; reading only the boolean would report an
  Enterprise `internal` repository as `private`, which is a different thing.
- **A running workflow reports its *status*.** A run in flight has no
  conclusion, and falling through to empty would make a repository whose build
  is running read as having no CI at all.

The configured URL is the **web** host. On Enterprise the API lives under
`/api/v3/`, which `WithEnterpriseURLs` appends — conflating the two would send a
user to `https://git.acme.test/api/v3/acme/api` when they asked to open a
repository in a browser.

**One rough edge, and §3.56 moved it rather than fixing it.** The explorer's
Type column read the vocabulary, so the personal account's row said
"Organization". GitHub calls the union "Owner", but taking that word into
`Vocabulary.Namespace` would make the configuration read "Default parent owner",
which is worse — and a third node kind would reintroduce the sum type the
two-types decision exists to avoid.

The column is a glyph now, and a glyph belongs to no forge, so the table no
longer makes the claim at all. The words moved to the help's **Row Icons**
legend, where a sentence has room to be right — which is the whole reason
`nodeTypeLabel` survives the column that used to be its only caller. The rough
edge is still there, in the legend; it is simply not repeated on every row.

Cost: **+0.55 MB** on the binary (24.4 → 25.0).

Worth knowing: **go-gitlab retries 5xx** with an exponential backoff — a test
serving 500 took 35 seconds, measured. Not a regression (it is the SDK's
default), but an unreachable instance makes the user wait behind a spinner.

### Redirects (DEVDESK-1075)

Both SDK clients are built on `sameorigin.NewClient()`, so the token stays on the origin of the
context's forge URL (scheme, host and port). `net/http` alone would forward GitLab's
`PRIVATE-TOKEN` anywhere, and `Authorization` to another port or scheme of the same host.

- A redirect to another origin is refused, whatever the method (`forge.ErrRedirected`).
- A `POST`, `PUT`, `PATCH` or `DELETE` redirected with 301, 302 or 303 on the same origin is refused
  too (`forge.ErrRedirectedChange`): repeated as a `GET`, its success would read as the change done.
- A 307 or 308 on the same origin, and a redirected read on the same origin, are followed.

`sameorigin.Guard` judges the answer below `http.Client`; `CheckRedirect` is its backstop and keeps
the limit of 10. `session.Backend` wraps every backend in `forge.GuardRedirects`, which replaces the
error with the bare sentinel, since what the SDKs wrap around it names the addresses. A new method
of `forge.Forge` that returns an error must be added to `redirectGuard`
(`TestGuardRedirectsReplacesARefusalInEveryMethod`).

Every send of a credential in the module is listed by the guard `internal/sameorigin/credential_guard_test.go`
(G1 to G3: an SDK client built outside `sameorigin.NewClient()`, a backend built outside `internal/forge/session`,
and a credential header or `SetBasicAuth`/`WithAuthToken` outside its listed site). A new send is added to
`credentialSites` with its redirect policy, or the guard fails.

A read that drops its error drops the refusal too: the counters of `DashboardStats`, the role and
CI decorations of a listing, and GitHub's personal namespace row.

## The vocabulary — `forge.Vocabulary`

What a forge is **called**, as opposed to what it can do. The distinction is
§3.6's and it is the whole design: "Group" against "Organization" is a *word*,
while nesting depth and the visibility set are *shapes* — they change what the
application can promise, and no wording helps with them. `Shape` carries the
second, `Vocabulary` the first, and neither grows conditionals for the other.

**Per forge, not neutral.** A GitLab user says *group*, a GitHub user says
*repository*; "namespace" is a third language nobody speaks and makes the
application read as an abstraction layer rather than as a tool. The *field
names* are neutral because the code has to be — a view cannot switch on which
forge it is talking to — but nothing a user reads is.

**Resolved from the config, not from the session.** `forge.VocabularyFor(
cfg.Forge.Type)`, not a method on `Forge` and not a field on `shared.State`:
the explorer's "not authenticated" footer line and the auth view's own title
both need the words *before* any session exists, so a value hanging off a live
backend would be missing exactly where it is needed most. Each view has a small
`vocab()` helper; the config is what every one of them already holds.

**No view writes anything specific to one forge into a string, and a test says
so.** `internal/ui/vocabtest` parses every `.go` under `internal/ui` and fails
on a string literal containing a forge **marker** — import paths excluded, and
one declared exception (`theme.ForgeIcon`'s own switch), on the model of
`keymap.DeclaredExceptions()`. A wording table nothing enforces drifts back one
message at a time, and the messages that drift are the ones nobody reads until a
GitHub context renders "GitLab not authenticated".

The markers are the two **names** *and* the token **prefixes** (`glpat-`,
`ghp_`, `github_pat_`, …), and the second half was added after the first half
missed something. The auth view carried `glpat-xxxxxxxxxxxxxxxxxxxx` as its
token placeholder for the whole of §3.6, and this test walked past it every
time: a token prefix is forge-specific **without naming a forge**, which is
exactly the shape a guard on names cannot see. `Vocabulary.TokenPlaceholder`
carries it now — shaped like a real value, because that is what a placeholder
is, while the prose about which prefixes exist lives in `TokenHelp`, where there
is room to name more than one.

**A command name is not vocabulary.** It is routing identity, the same for both
forges (§3.6 step 8 makes it `git-auth`), so a message quoting one builds it
from `command.ViewGitlabAuth` rather than writing it out. That is also what
makes the message survive the rename instead of quietly outliving it.

**The icon is the theme's, keyed on the same constant.** `theme.ForgeIcon` and
`forge.VocabularyFor` are two tables because a domain package must not import
the UI — but both switch on `config.ForgeGitLab` / `config.ForgeGitHub` rather
than on a literal, so there is one spelling of "gitlab" in the application and a
new forge cannot be half-added.

What is *not* in the vocabulary, and deliberately: the visibility set (a shape,
on `Shape`), the humanised role (the backend's, because GitLab's numbers and
GitHub's words do not align), and the token prefix as a *check* — it is a hint,
`TokenPlaceholder`, and DevDesk validates nothing, so saying "must" about it is
how a user comes to believe a working token is broken.

Sites it took over: the explorer's title, its loading line, its signed-out
footer line, its Type column and its help; the auth view's title, help,
URL label and both "not configured" messages; the dashboard's Code box, its
tree root and its help; the configuration view's forge tab — its title, its
icon, its URL example and two field labels; and `CreationForm`'s two resource
types.


## The CI status vocabulary (D66)

`Repository.CIStatus` is a **closed set of words, and it is GitLab's**:
`created`, `waiting_for_resource`, `preparing`, `pending`, `running`,
`success`, `failed`, `canceled`, `skipped`, `manual`, `scheduled`. They are
declared in `internal/forge/cistatus.go` and listed by `CIStatuses()`.

The choice is historical rather than principled — GitLab was the only backend
when the field was added, so its own word went straight into the explorer's CI
column. Keeping it is still right: eleven values against GitHub's nine, and it
separates "queued" from "not started", so translating GitHub onto it loses less
than the reverse would.

**A promise that only a comment made was not kept.** `lastWorkflowConclusion`
claimed to return "the same words the GitLab backend reports" and returned
GitHub's: of the nine outcomes Actions can produce, only `success` and `skipped`
happen to be spelled the same. `failure`, `cancelled` and `in_progress` reached
the CI column as raw text truncated to its six cells — `failu…`, `cance…`,
`in_pr…` — and, worse, coloured by `pipelineStatusStyle`'s default branch, which
is the **warning** style. A broken build read as a caution, in the one column
that exists to make a broken build obvious.

Four GitHub outcomes have no counterpart and are folded rather than dropped,
each on its own argument:

| GitHub | becomes | why |
|---|---|---|
| `timed_out`, `startup_failure` | `failed` | GitLab kills a timed-out job as `failed`; folding reports what GitLab would have |
| `action_required` | `manual` | a run waiting for an approval is exactly what GitLab calls manual |
| `neutral`, `stale` | `skipped` | GitHub renders both the way it renders skipped, and skipped is the only grey this set has |
| `queued`, `requested`, `waiting`, `pending` | `pending` | GitLab's four pre-run states differ to a scheduler, not to a reader |

**An unrecognised value becomes the empty string, never itself.** That is what
`Repository.CIStatus` documents for a value a backend has no equivalent for, and
it is the difference between an empty cell and six characters of a platform's
internal spelling.

**Two tests hold the contract, and neither existed before.**
`TestTheBackendOnlyEmitsDeclaredStatuses` walks the GitHub mapping tables and
refuses an output `CIStatuses()` does not declare;
`TestEveryDeclaredCIStatusHasAnIcon` walks the same list from the view and
refuses a status `pipelineStatusLabel` has no glyph for. The second is what
found the GitLab half of the defect: `created` and `scheduled` were missing from
that switch and printed their own names too.

The view's `default:` branch survives both. It is unreachable for a backend that
keeps the promise, and it is what a backend that breaks it should hit — a
truncated word is a bad answer, and no answer at all is worse.
## The sign-in view while it authenticates (DEVDESK-375)

`internal/ui/forge/auth` no longer replaces its body with a spinner while a
login is in flight. The form stays on screen (it ignores keys meanwhile, as
before) and the footer shows `Authenticating...` with the shared activity dot
(`Status{Activity: true}`). `Model.WantsBlink()` returns `authenticating`, so the
router animates the dot from `jobs.FrameMsg`. A refused submit's field error
(`validation.Status()`) wins over the line, and a timed footer message hides it
for its 3 seconds (Rule 128 precedence). The view holds no `spinner.Model`.

## The explorer table (§3.56)

Eight columns, in this order: **icon, Name, Slug, Visibility, Role, CI, Created,
Activity**. Two of them are glyphs.

The **first** carries the node kind and follows Rule 125 — untitled, two cells,
no comparator, no search key. It replaced a thirteen-cell `Type` column printing
"Group" or "Organization", and the eleven cells it returns go to Name and Slug,
the two columns that identify a row.

**Visibility** is a glyph under its own whole word: a globe for public, a shield
for internal, a lock for private, and an **empty cell** for anything else — a
forge that grows a fourth value must not be shown one of the three that exist.
The word stays because it is what makes the three decodable without a legend,
and it costs nothing: the column is exactly ten cells, the width of its own
header. That is affordable only because the column **stopped sorting** — every
sortable column reserves two cells for an arrow, sorted or not
(`datatable/widths.go:askFor`), and three visibilities in an order nobody would
agree on were never a sort worth the width.

The glyphs are deliberately none of the workspaces set. `ws` lists what is on
disk and `exp` lists what the forge holds; a row that looked the same in both
would claim they are the same object.

**The table opens unsorted** (`SortColumn: -1`), which is not a change of
behaviour: `loadChildren` stacks namespaces then repositories, and the sort by
node type it replaced is the identity on that list. What is gained is that `.`
now has "no sort" as a stop, so the forge's own order is reachable again after
cycling away from it — a sort by type could never express that.

## The forge index, and `g` (§3.93)

The explorer reads the router's index (`shared.State.ForgeIndex`, see
`app-shell.md`) for two things.

**A level appears before the forge answers.** On opening, the roots come from
the index (`seedFromIndex`); on `→`, a group's children do (`indexedLevel`). The
level is then read from the forge anyway, decorated, **behind** what is shown
(`refreshLevel`): the table keeps its rows, the breadcrumb and the shortcuts,
and the footer says `Updating from GitLab...` with the shared activity dot
(`Status.Activity`). Only a level the
index does not know waits on the forge, as every level used to.

- **The answer is laid over, not swapped in** (`mergeLevel`). A node that stayed
  keeps its pointer — its children, its place in the navigation stack if the user
  is inside it — and takes the forge's fields; one that went is dropped; the
  cursor stays on the same path. Swapping the slice would have orphaned a path
  the user had already drilled through.
- **`TreeNode.Fresh`** says a level came from the forge in this session. A level
  that is not fresh is read again when shown; one that is, is not.
- **The index is corrected by what is shown.** Each decorated answer replaces its
  level in the index (`ReplaceLevel`), creates add to it (`With`), deletes remove
  a subtree (`Without`) — so `g` stops offering what the user has already seen
  gone, without waiting for the next walk.
- **An answer older than a create or a delete is discarded.** Creating and
  deleting are allowed while a level refreshes behind the index — nothing blocks
  — so a refresh can be read before the forge confirmed the change and land
  after it. Laid over the level it would drop the created row or bring the
  deleted one back, and tell the index the same. `levelChanged` marks the
  refresh `Stale` (`rootsStale` at the root), and its answer is thrown away and
  the level asked again. A delete also leaves the row's **own** level
  (`deleted.Parent`), not whichever level is on screen when the forge answers.
- **Whether a load blocks is recorded when it starts** (`TreeNode.Blocking`), not
  read off `Children` when it answers. A level the user was waiting on can be put
  on screen from the index before the forge replies — the walk landed, then `g`
  or `←` `→` reached it — and `showIndexedLevel` then turns the load in flight
  into the refresh behind those rows. Deciding from `Children` at answer time
  took it for a refresh from the start and never cleared the view's loading
  state, which also kept `N` refused.
- **A failed refresh keeps the rows** and says so in the footer (`Error` level):
  they are true as of the last walk, and replacing them with an error state would
  throw that away. A level with nothing on screen still fails the old way.

**`g` jumps anywhere.** The workspaces view's prompt (`internal/ui/fuzzy`) over
every entry of the index, matched by path. `Enter` on a namespace lands inside
it, on a repository onto its row. Every ancestor is in the index, so the stack a
drill-down would have built one `→` at a time — `[nil, g1 … g(d-1)]`, the root
pushed as `nil` — is built in one go (`jumpTo`), reusing tree nodes where they
exist; no request is made on the way, and the level landed on is refreshed like
any other. A path gone since the prompt opened is refused with a `Warn`; a
repository gone from a level that is still there lands in that level, with the
same `Warn`. Without
an index yet the prompt opens anyway and waits (`Indexing GitLab...`); the
router's next broadcast fills it. `g` is greyed without a session. `tab` in
the prompt flips between fuzzy and exact matching, the same finder as in ws;
the scorer and the exact sort order are described in `workspaces.md`
("Exact mode", DEVDESK-678). The prompt opens in fuzzy each time.

## Creating and deleting — the row is the progress

`N` and `D` are network calls, and the tree used to answer neither of them while
one was in flight. A create ran `handleRefresh()` on the way out: the table was
emptied and re-listed from scratch, so for the whole of the round trip the user
saw a blank body and a footer with nothing in it — and then the thing they had
asked for, with no thread connecting the two.

**The row goes on screen when the request goes out.** `insertCreatingNode` puts
a `TreeNode{Creating: true}` at the level being browsed, keyed on the path
predicted from the parent and the slug; the activity dot rides in column 0,
where the kind glyph will be (see below). When the forge answers,
`settleCreating` swaps the placeholder for the real node **in place** — no
refresh, because the forge has just said what it made and re-listing the tree to
learn it would empty the table a second time. A failure takes the row away again
and says so in the footer.

**Column 0 is the activity column** (`datatable.IndicatorColumn`, DEVDESK-147).
At rest it is the kind glyph (`restIcon`), or the checkbox while a clone
selection is open. While the forge is asked something about the row it is the
registry's dot instead. `explorerRow.Activity` is stamped by `rowsFor` from
`rowState`, which reads `components.DescribeRow` over the `ChangedMsg` copies
(`Runs`, `Failures`, `Context`; Rule 110). The blink phase is read by the table
at render: `handleFrameMsg` calls `SetBlinkPhase(msg.Blink)` and rebuilds no
row. The explorer has no spinner of its own any more (DEVDESK-341): the
first-load and refresh lines in the footer (`Loading ...`, `Updating from ...`)
carry the shared activity dot, and `WantsBlink()` (`activity_wants.go`) returns
`status().Activity`, so the router runs its blink chain exactly while a load
line is displayed (not while a clone, a selection or an error masks it). Under
`app.motion: static` the dot is steady.

Which kinds a row answers for (`rowKinds`):

| Row | Kinds read |
|---|---|
| any row | `delete` |
| a placeholder (`Creating`) | `delete` and `create` |

`index` and `clone` runs are never read on a tree row. A real row that shares
its path with an in-flight create no longer blinks for it.

**A failed delete keeps its row and shows `⊗`** until the next attempt on that
row (`Start` clears it; success forgets it), per context, from the registry. It
survives `ctrl+r`, a trip to `:jobs` and a rebuilt view. In selection mode a
failed row is shown at rest (its checkbox), so the selection stays readable;
running rows keep their dot, because the toggle refuses them.

**A failed create is an event only.** The placeholder is dropped
(`settleCreating(target, nil)`), so there is no row to mark: the cause is the
footer error (3 s) and the failed run in `:jobs`. The failure is never painted
on a tree row, because its key is the *predicted* path and could be that of a
healthy existing row.

**Footer.** With a row selected (not in selection mode), `status()` sets
`Status.Detail` from the row: `● Deleting <path>`, `● Creating <path>`, or
`⊗ <path>: last delete failed — check logs`. It rides next to the loading or
refresh line when both apply. Events come from `components.FailureEvent`:
`Failed to delete <path> — check logs` and `Failed to create <target> — <cause>`
(`Failed to create g/app — template unavailable — nothing was created` when the
template could not be fetched).

**No group-loading dot.** `TreeNode.Loading` is not drawn on a row: `→` makes
the group the current level at once, so it is no longer a visible row while its
children load. That load stays the footer line `Loading GitLab groups...`.

**Not cancellable, not queued.** Both runs are built with
`jobs.NewImmediateRun`, so `:jobs` shows them running and greys `K`. The
explorer offers no `K` itself. The clone list is on the activity column too
(DEVDESK-148, see "The clone is a run of the registry" below).

Three things follow, and each is the reason for a piece of the shape:

| | |
|---|---|
| The path is a **prediction** | the row needs a key before there is an answer. The forge is free to differ, so `Target` travels on the message — it is the only thing that can still find the row that was put on screen |
| The blink phase comes from the **broadcast** | `jobs.FrameMsg.Blink`, read at render. The explorer used to run its own spinner chain, which stopped on `!m.loading`, so a phase taken from it froze the moment the tree settled; that chain is gone (DEVDESK-341) and the broadcast is the only source. It is D5's argument, reached from the other side |
| The row is **inert** while it blinks | `actionable()` refuses it, `GetShortcuts` greys `D`, and pressing the key says which of the two reasons applies (Rule 130). A placeholder carries no identifier, so an action addressing one would send an empty ID |

Both are `jobs` runs (`KindCreate`, `KindDelete`) rather than a local flag — see
the jobs registry in [`app-shell.md`](app-shell.md) for why a single-item run
still earns one. The delete keeps its row and takes the same dot: a row that
vanished before the answer came would be claiming something that has not
happened yet.

### The Visibility field is narrowed by the parent (D71, GitLab only)

GitLab refuses a subgroup or a project created more open than the group it
goes into — offering `public` under a private group is a create call the API
answers with an error, not a value it silently clamps. Before D71 the form
offered all three of `Shape.Visibilities` regardless, so the refusal was
something the user only learned after submitting.

`Shape.VisibilitiesUnder(parentVisibility)` is the prefix of `Visibilities`
up to and including the parent's own value — the list is most-private-first
(the same ordering `DefaultVisibility` already relies on), so a prefix is
exactly "no more open than this". The explorer stashes the parent's
visibility alongside its name and ID when `N` is pressed
(`creationParentVisibility`, empty at the root) and reads it back when the form
opens, next to `m.shape()` — resolved from the config the same way
`vocab()` is, so the closed set does not depend on a live backend having
answered yet. `CreationForm` itself takes the narrowed slice as a plain
parameter: it has no notion of a parent or of which forge it is talking to,
the same separation `resourceTypeLabels` already draws for the vocabulary.

**Gated by `Shape.RestrictsVisibilityByParent`, true for GitLab only.** An
organisation on GitHub is not itself public/private/internal the way a
GitLab group is, so there is nothing above a repository to narrow against —
`VisibilitiesUnder` answers the full list regardless of `parentVisibility`
there, the same as it does at the GitLab root (`parentVisibility == ""`,
nothing above this level either).

A narrowed field also gets a note next to it (`SetVisibilityNote`) — without
one, a single remaining choice under a private group reads as a `←→` that
stopped working rather than one with nothing else to offer.

## The explorer clone

`C` in the explorer opens a **selection mode** over the same tree, and `enter`
starts a **pipeline** that discovers and clones at once (§3.16). It replaced a
single `Cmd` covering a whole subtree behind a modal reading `"Pulling..."` —
several minutes indistinguishable from a freeze on a large group.

The line that holds it together: **the explorer creates what does not exist,
workspaces reconciles what does.** A repository already on disk is skipped
untouched, so the explorer never needs to know what a dirty working tree is and
the per-row states collapse to five — queued, cloning, cloned, already there,
failed. Updating an existing clone is §3.17's `sync`, in workspaces.

Those five states are where `jobs.ItemState` came from, and since §3.58 they
*are* it: this screen is the item level of a clone run (D3), rendering a record
the router owns rather than keeping one of its own.

| Mode | Screen | Keys |
|---|---|---|
| `ModeSelecting` | the tree, with a checkbox in the icon column | `space` ticks, `←→` drill, `enter` confirms, `esc` cancels |
| `ModeCloning` | a flat list, one row per repository | `esc` cancels, then closes |

**The selection is roots plus exclusions, never a list of repositories**
(`selection.go`). A positive list cannot be built when a group is ticked without
enumerating its children — the full API walk, run at selection time, which is
the freeze moved one screen earlier. "This group, minus these" needs to know
nothing about what the group contains, so a group nobody has expanded can still
be ticked, displayed with the right tri-state, and walked. It is the only
representation compatible with discovering as you clone.

The **nodes** are kept separately, in `Model.selectionNodes`: the walk has to
start from one, and a root ticked three levels down is no longer on screen once
the user has come back up. The selection itself stays paths-only, which is what
lets it answer for paths nobody has fetched.

**The check state travels on a row type.** `datatable` columns are built once in
`New` and close over nothing, so the table moved from `Model[*TreeNode]` to
`Model[explorerRow]` (`row.go`) — the `imageRow` pattern. The state must **not**
move into `datatable`: `SetItems` replaces the items on every drill-down, while
the selection spans levels the table has never shown. `RenderCheckboxTri` styles
its output and so cannot go in a cell; `checkboxIcon` is the glyph without it
(Rule 122).

The checkbox **rides on the icon cell** rather than taking a column of its own.
A column would cost four cells on every screen to say nothing on all but one of
them, and at 80 columns the explorer has none to spare.

Since §3.56 that cell is two wide (Rule 125), so the checkbox and the kind glyph
cannot sit side by side — the box replaces the glyph. **What keeps the sharing
honest is the colour**: `iconStyle` paints `theme.IconRoleNamespace` or
`theme.IconRoleRepository` in both modes, so a ticked row still says group or
repository by hue. That is the one thing the icon-colour roles were added for,
and it is why they are not decoration.

### The clone is a run of the registry (§3.58, D3)

`cloneList` used to hold five states, a slice of rows, an index keyed on the
path and a spinner frame of its own. That was the fifth bookkeeping beside the
four `internal/jobs` replaced — and the one the plan named as the prototype to
generalise, because it was already a jobs view for a single kind.

It renders the run now, and owns none of it:

| | |
|---|---|
| the rows | `jobs.Run.Items`, from the snapshot the router broadcasts |
| the activity column | column 0 of the clone table: `components.ItemIndicator` over the item state, blink phase from `jobs.FrameMsg.Blink` stored with `SetBlinkPhase` and read at render (Rule 125). No row is rebuilt per frame; `Model.jobFrame` and `cloneRow.frame` are gone |
| "finished" | `Run.Finished()`, not a flag this screen sets |
| the mapping | `CloneEventMsg.Transition()` — the clone's own vocabulary, in the clone's package, which is what `jobs.Reporter` exists for |

**A clone run is *open***, and it is the only kind that is. Every other launch
site knows its full target list when it dispatches, which is what makes "8
waiting" sayable (D10); the clone's walk *is* what finds them, so
`jobs.NewOpenRun` registers a run with none and `Registry.Discover` adds each as
the walk turns it up. An open run is **never finished** whatever its items say —
a walk that has found three repositories and cloned all three is still going,
and settling it there would stop the spinner and print a summary the next
repository contradicts. `CloneRunFinishedMsg` seals it, through `jobs.Sealer`: a
second interface because a closed channel names no target.

What this buys is the thing D3 asked for: **`:jobs` shows the same clone the
explorer is rendering**, without either copy being authoritative and without the
explorer having to be on screen for its rows to keep moving.

**The clone list on the activity column (DEVDESK-148, A-10b).** Column 0 is
`datatable.IndicatorColumn` (untitled, no `Less`, no `Search`, no rest icon: a
clone row has no resting state). One alphabet with the `:jobs` targets level:

| Item state | Glyph | Status word |
|---|---|---|
| queued | `◴` | `queued` |
| running | blinking `●`/`○` | `cloning` |
| done | `◉` | `cloned` |
| skipped, already on disk | `⊖` | `already there` |
| skipped, queued clone cancelled with `esc` | `⊖` | `cancelled` (`Item.Detail == jobs.CancelledDetail`) |
| failed | `⊗` | `failed` |

The Status column holds the word only, coloured like the State word of `:jobs`
(`indicator.Style`, so `cloned` is not green). **Several rows blink at once**:
clones run in parallel (`forge.pull.parallel_jobs`), so every running item
blinks and every queued one stays `◴`; with one job there is one blinking row.
`handleFrameMsg` calls `clone.table.SetBlinkPhase`; a new clone list copies the
tree's current phase so its first frame matches. `.` cycles Repository, then
Status (Discovery order is kept, `SortColumn: -1`).

**Footer in clone mode.** `status()` sets `Status.Text` to `cloneStatusLine()`
(the progress) and `Status.Detail` to `components.DescribeItem(jobs.KindClone,
row).Detail` for the selected row, in every state: `⊗ Clone of alpha/api failed:
<cause>`, `⊖ Clone of alpha/api skipped — already on disk`. The progress is
laid out last, so a narrow footer cuts the cause and keeps the progress. The
run-end summary (`Failed to clone alpha/api and 2 others — check logs`, 3 s
`Error`) is unchanged; once it expires the selected row's detail is back. A clone that was sent the
forge token and that the forge redirected (DEVDESK-1031: the token never follows a redirect) has the
fixed Detail `the forge redirected this remote: set its final URL` (`git.RedirectedCause`, set by
`CloneEventMsg.Transition()` when `git.ForgeRedirected`), and the run-end summary then ends with it
instead of `check logs` (`cloneList.redirected`).
`cloningShortcuts()` does not depend on the selected row (Rule 130).
A skipped clone carries the Detail `already on disk` (`CloneEventMsg.Transition()`),
so `:jobs` says why too.

**Widths** (Rule 116, inside = width − 2): dot 2 + Repository 30 + Status 13,
each plus 2 of padding, is 51 and always fits at 60 columns; the Detail column
(20) joins from a width of 75.

**`ActivityTables()` reports `explorer/clone-list` even without a run**, from
`newCloneTable()` (the one constructor, resized to the view), because the
activity guard builds the explorer with no clone and must check the table at 60
columns. Nothing renders that table.

**Causes are redacted (`jobs.SafeCause`, D97 closed for the clone path).** A git
or forge error can carry a URL with credentials, and the footer, `:jobs` and
screenshots would show it. `jobs.SafeCause(err)` (`internal/jobs/cause.go`)
removes the userinfo of any `scheme://`, the values of query or fragment
parameters whose name contains `token`, `password`, `passwd`, `secret` or `key`,
and the credential of `Authorization` and `PRIVATE-TOKEN` headers. The scp form
(`git@host:path`) is left alone; nothing else is rewritten or classified. It is
applied at the producer, to the `Transition.Detail` of `cloneEnded`,
`cloneWalkFailed` and the forge index walk (`app/forge_index.go`), and to the
matching `log.Printf` calls. `jobs.CancelledDetail` is the shared constant for
the `cancelled` Detail written by `Registry.Cancel` and `CancelItem`; views read
it to tell a cancelled item from one already on disk.

Known limits: the index job's `Target` is the unmasked `forge.URL`, and error
text in other places of the `explorer` package, outside the clone path, may
still carry a header. See D103 in `docs/backlog.md`.

**Two cancellation scopes, and the distinction is the point** (`pipeline.go`).
`cloneRun.cancel` is a `context.CancelFunc` covering **discovery only** — HTTP
reads, which cancel safely. A `git clone` is never interrupted: a context that
kills one leaves half a repository on disk, which is exactly what this avoids.
So `esc` cancels the walk and the scheduler stops issuing work, the running
clones are awaited, and the footer says `Cancelling — 3 clones finishing`. A
second `esc` must not force.

`esc` goes **through the registry** (`jobs.CancelOpenMsg`), which holds the
cancel function from the launch. Calling the pipeline's own would stop the walk
behind the record's back and leave `:jobs` claiming the run finished on its
own — the distinction `Run.cancelled` exists to keep. Cancelling also seals:
the walk that would have closed the run is precisely what was stopped, so
leaving it open would keep it unsettled for the life of the session.

The message names a **kind**, not an identifier. A progressive run belongs to a
screen that owns the display while it goes, so there is one open clone at a
time and the view can name it without holding a `JobID` — the registry state D1
keeps out of views.

`cloneWalkFailed` is a kind of its own: a group that cannot be listed gets a
failed row naming the **group**, because the repositories under it were never
discovered and no other row can stand for them.

The **failures are named when the run ends**, in the footer and the log. The
list is discarded on `esc` and workspaces records only the successes — a clone
that failed wrote nothing, so that report is the only one there will be.

`gitlab.pull.include_archived` is read by `listGroupChildren` and **only by the
clone**: browsing lists everything the forge has.

**A clone may never prompt, and `gitlab.Clone` is where that is enforced.**
Sending git's streams to the null device does not prevent a credential prompt —
it prevents git asking *itself*, after which the **credential helper** takes
over, and a helper is a separate process. Git Credential Manager writes
`info: please complete authentication in your browser` to the console directly,
over the top of the rendered frame, then waits. Bubble Tea cannot recover a
frame something else has written into: two frames end up visible at once, and
the row spins with nothing on screen saying why. Observed, not theorised.

So `cloneEnv` shuts every interactive path — `GIT_TERMINAL_PROMPT=0`,
`GCM_INTERACTIVE=never`, both askpass hooks, ssh in `BatchMode` — and the token
DevDesk already holds is passed as `http.extraHeader` **through the
environment**: argv is readable from the process list, and the `user:token@host`
URL form is written into every cloned repository's `.git/config` and stays
there. A stalled transfer is bounded by `http.lowSpeedLimit`/`lowSpeedTime`
rather than by killing the process, so git cleans up after itself and decision
12 still holds.

The consequence to keep in mind: with the helper out of the loop, a context
whose stored token is missing or under-scoped **fails** rather than falling back
to a browser. That is the intended trade — a failed row naming git's reason
beats a spinner that never resolves — but it makes the token the only way in.

