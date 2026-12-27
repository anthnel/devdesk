# OC-97 — Choose the Kubernetes version in the `N` form (DEVDESK-1058)

One PR, branch `feat/oc-97-kubernetes-version`. Builds on OC-60b (the node image table), OC-63a2 (the form) and
OC-91 (the Workers field, D250: the pattern this field follows). MoSCoW Must, effort M.

## Source of the digests (criterion 2), checked 2026-12-27

Read from the official release notes through the GitHub API (`gh api repos/kubernetes-sigs/kind/releases/tags/<tag>`,
section "Images pre-built for this release"), byte for byte. Both notes also say: "You *must* use the `@sha256`
digest to guarantee an image built for this release". 0.32.0 adds: "we cannot guarantee full compatibility of node
images between kind releases". That is why the table is keyed by tool version.

| Tool | Kubernetes | Image |
|---|---|---|
| 0.33.0 (published 2026-08-26) | 1.37.0 (tool default) | `kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5` |
| | 1.36.4 | `kindest/node:v1.36.4@sha256:099e049362a1526b2db71494e1947aae99bd16290d7c895f2b7ea312e3cbfaed` |
| | 1.35.8 | `kindest/node:v1.35.8@sha256:07b2536e30b803ed61d1677a79df6115f798ce64c80f9e22f6ed45afd09323c0` |
| | 1.34.11 | `kindest/node:v1.34.11@sha256:44e222ee2132dab25ff87301682f89eb82c7880ea3a1bf543bfe9708fd08d67d` |
| 0.32.0 (published 2026-06-02) | 1.36.1 (tool default) | `kindest/node:v1.36.1@sha256:3489c7674813ba5d8b1a9977baea8a6e553784dab7b84759d1014dbd78f7ebd5` |
| | 1.35.5 | `kindest/node:v1.35.5@sha256:ce977ae6d65918d0b58a5f8b5e940429c2ce42fa3a5619ec2bbc60b949c0ac95` |
| | 1.34.8 | `kindest/node:v1.34.8@sha256:02722c2dedddcfc00febf5d27fbeb9b7b2c14294c82109ff4a85d89ac9ba3256` |
| | 1.33.12 | `kindest/node:v1.33.12@sha256:3f5c8443c620245e4d355cfe09e96a91ead32ceaa569d3f1ca9edf0cb2fe2ff4` |

The two defaults are the same bytes as `KIND_N_NODE` and `KIND_N1_NODE` already in `versions.env`.

## Questions bloquantes (the orchestrator asks; the defaults let steps 1 to 6 start)

1. **Criterion 3: what the greyed field says.** When the tool version was not tested, or could not be read, DevDesk
   cannot know the Kubernetes version the tool will use. The tool has no command that prints its default image, and
   OC-60b forbids a guessed "nearest" entry (exact match only). So "shows the tool's default version" can only be a
   label, not a number. Options: (a) `Cluster tool default` (or `From profile` when the profile gives an image),
   dimmed, with the reason under it; (b) run the tool or inspect its binary to find out (no supported way, so
   fragile); (c) show the nearest tested table (contradicts OC-60b and criterion 2). **Recommended: (a).** It blocks
   only the wording in step 4.
2. **Criterion 6: one-time check, or part of every lab run.** 16 creations in total: 4 images x 2 tool lines x
   (Docker, Podman). One creation takes 102 to 227 s and half of them need a second attempt (D205). Each line pulls
   3 more images of about 1 GB at each pass. Options: (a) an opt-in flag of `contract.sh` (`--all-node-images`),
   run for this story and again at each bump of the tool, with a measurement report; (b) part of every
   `cluster-contract` run (about +15 to 20 min and +3 GB per configuration). **Recommended: (a).** It blocks only
   steps 7 and 8.

## Hypotheses (the prudent choice, stated so a reviewer can overrule)

- H1. **Field position:** Profile, Workers, Kubernetes, Name, Create. Up and down move between them with no wrap. The
  initial focus does not change (Profile when there are several profiles, Name otherwise).
- H2. **Values, in order:** `From profile` comes first, and only when the profile itself gives an image on at least
  one node. Then the versions of the table, newest first (`1.37.0`, `1.36.4`, ...). The start value is `From
  profile` when offered, otherwise the newest version. The default profile never offers `From profile`: its image is
  generated, not the user's.
- H3. **A user profile with no image on a tested tool** starts on the newest version, so its image is now pinned. In
  both tested releases the newest entry is the tool's own default, so the Kubernetes version stays the same and the
  warning "A node has no image..." goes away. With an untested tool such a profile is unchanged (no image).
- H4. **Choosing a version** sets that image on every node of the effective profile (control planes and workers,
  after `WithWorkers`). The load balancer node of a multi-control-plane profile is the tool's and is not affected.
  `From profile` changes nothing. The profile is never written.
- H5. **The choice is not remembered.** Changing the profile resets the field to the new profile's start value, and
  reopening the form starts again (the same rule as H2 of OC-91).
- H6. **Identity at the start value:** for the default profile on a tested tool, the effective profile equals
  `DefaultProfile(caps, tool)` (deep equal), so the native configuration and the recorded fixtures do not move.
- H7. **Summary line `Kubernetes`:** `1.37.0`; `1.36.4, from the profile` when every node image of the profile is
  exactly one table entry; `from the profile` otherwise; `chosen by the cluster tool` (the existing `msgToolChooses`)
  with no image and no table.
- H8. **"A missing image is downloaded as today":** nothing changes. The cluster tool pulls the image. DevDesk never
  pulls it (G8). The user page says an image not yet on the machine is downloaded at creation (about 1 GB).

## Decision to record as D253 in `docs/backlog.md` (step 6)

**D253: the creation form offers the Kubernetes versions published for the tested version of the cluster tool, each
pinned by digest. It overrides the node image of the cluster created without saving the profile. Outside a tested
version the field is greyed, with its reason, and creation stays possible (D14). OC-97, DEVDESK-1058, 2026-12-2x.**

- Decision:
  1. `Capabilities.KubernetesImages` maps a tested tool version to its Kubernetes versions, newest first, each
     pinned by digest as published in the release notes of that tool version. The backend declares it. The first
     entry is `NodeImages[v]`, and `internal/kind` derives `NodeImages` from it, so there is one literal.
  2. The table is kept with `tools/engine-vms/versions.env` (`KIND_N_NODE`, `KIND_N_NODE_2..4`, the same for
     N1), and a test compares them.
  3. `Kubernetes` is a cycle field (Rule 132) whose choices follow H2.
  4. It is greyed (Rule 130) for an unreadable version, an untested version, or a single choice.
  5. The checks are computed for every (workers, version) pair in the one Cmd at opening. This extends D250 (3).
  6. The lab check of every table entry is an opt-in run of `contract.sh` (per question 2) that proves the
     version through `/version` inside the control-plane node.
- Alternatives rejected:
  - A free text field for an image. The YAML profile already does that, and a free field is unpinned.
  - Offering the images of another tool version. The release notes refuse that guarantee.
  - Computing the image warnings in `Update`. Two places would then say the warnings (D250).
  - Remembering the choice in the context.

---

## Steps

Order: 1, then 2 and 3 in parallel (2 needs only 1). 4 after 3. 5 after 4. 6 after 2, 4 and 5. 7 after 2, in
parallel with 3 to 6. 8 last, on the lab, after 7.

Every step: run the focused `go test ./<package>`, then `mise run lint`. Run `mise run ci` before the PR. No
`t.Parallel` in `internal/ui/clusters` or `internal/kind` (seams, registry).

### 1. The neutral model: `internal/cluster` (`kubernetes_images.go` new, `capabilities.go`, `clustertest/conformance.go`)

```go
// KubernetesImage is one Kubernetes version a backend offers for a tested version of its tool (OC-97).
type KubernetesImage struct {
	Version string // "1.37.0": no leading v, three numbers
	Image   string // repo:v<Version>@sha256:<64 hex>, as published for that tool version
}

// Capabilities gains:
//   KubernetesImages map[string][]KubernetesImage // key a Tool.Version; newest first; [0].Image == NodeImages[key]

// KubernetesImagesFor is the list of t's version, matched exactly, as a copy; nil when the version is
// empty, untested or has no entry.
func (c Capabilities) KubernetesImagesFor(t Tool) []KubernetesImage

// WithNodeImage returns a copy of p whose every node has image; "" returns p.Clone(). A profile with no
// node becomes one control plane with image. p is never modified.
func (p Profile) WithNodeImage(image string) Profile

// GivesNodeImage reports whether at least one node of p names an image.
func (p Profile) GivesNodeImage() bool

// KubernetesOf is the version of images whose image every node of p names, exactly; false when the
// nodes name none, several entries, or an image outside images.
func (p Profile) KubernetesOf(images []KubernetesImage) (string, bool)
```

- `clustertest.checkNodeImages` gains `checkKubernetesImages`:
  - every key is in `TestedVersions`;
  - every tested version has at least one entry, unless `DefaultImagePinned`;
  - `[0].Image == NodeImages[v]`;
  - each `Version` matches `^\d+\.\d+\.\d+$` and is unique within its list, in strictly descending numeric order;
  - each `Image` is pinned by digest, in the `DefaultImage` repository, with the tag `v<Version>`;
  - for every entry, `DefaultProfile(caps, tool).WithNodeImage(img)` passes `Validate` and has no warning.

  A failure message says `KubernetesImages`.
- The Fake keeps `KubernetesImages` nil by default (no `TestedVersions`): every existing view test is unchanged.

Tests (`kubernetes_images_test.go`, `clustertest/conformance_test.go`):
- `KubernetesImagesFor`:
  - an exact version returns its list;
  - `"0.33.1"`, `"0.33"`, `""` (even with a `""` key) and an untested version return nil;
  - editing the result leaves the next call unchanged.
- `WithNodeImage`:
  - `[cp a, w b]` with `X` gives `[cp X, w X]`;
  - `""` gives a deep-equal copy;
  - nil nodes with `X` give `[cp X]`;
  - the input is not aliased;
  - Ports, Mounts, APIAddress and Name are copied;
  - the result passes `Validate()`.
- `GivesNodeImage`: false for nil nodes and for `[cp "", w ""]`; true for `[cp "", w b]`.
- `KubernetesOf`:
  - every node on the 1.36.4 entry returns ("1.36.4", true);
  - mixed entries, an image outside the table, a missing image or nil nodes return false.
- Conformance on a lying backend, using the recording `TB`: an entry out of order, a tag that is not `v<Version>`,
  `[0]` different from `NodeImages`, an unpinned image, a foreign repository, an untested key and a duplicate each
  fail, and the message says `KubernetesImages`.

Done when `go test ./internal/cluster/...` is green.

### 2. The backend table: `internal/kind/capabilities.go`, `backend.go`, `tools/engine-vms/versions.env` (depends on 1)

- `versions.env`: add `KIND_N_NODE_2`, `KIND_N_NODE_3`, `KIND_N_NODE_4`, `KIND_N1_NODE_2`, `KIND_N1_NODE_3` and
  `KIND_N1_NODE_4` with the values of the table above. Keep `KIND_N_NODE` and `KIND_N1_NODE` unchanged (the
  default, read by `contract.sh` and `verify.sh`). Add a comment with the source (release notes, "Images pre-built
  for this release", read 2026-12-27) and that the order is newest first.
- `capabilities.go`: one literal, `var kubernetesImages = map[string][]cluster.KubernetesImage{"0.33.0": {...4},
  "0.32.0": {...4}}`, and `nodeImages = defaultImagesOf(kubernetesImages)` (each list's `[0].Image`). Then
  `capabilities.KubernetesImages = kubernetesImages`.
- `backend.go` `Capabilities()`: deep copy. `maps.Clone` is shallow, so each slice must be cloned too.

Tests (`node_images_test.go`, extended):
- `TestEveryTestedVersionOffersTheKubernetesImagesOfVersionsEnv`: for N,
  `[KIND_N_NODE, KIND_N_NODE_2, _3, _4]` equals the `Image` of `KubernetesImagesFor(N)` in order, and the same for
  N1. Each `Version` is the tag without `v`. Use the shared `keepInSync` message.
- `TestTheKubernetesVersionsAreThoseOfTheReleaseNotes`: a golden list taken from criterion 1 (`1.37.0, 1.36.4,
  1.35.8, 1.34.11` and `1.36.1, 1.35.5, 1.34.8, 1.33.12`), exactly 4 per tool version.
- `TestKubernetesImagesAreACopy`: edit a returned slice entry and the next call is unchanged. Run on both engines.
- The existing `TestEveryTestedVersionHasANodeImage` and `CheckBackend` stay green (`NodeImages` is derived).
- `internal/testutil/enginecontract/script_cluster_test.go`: the format check over `KIND_N_NODE` and `KIND_N1_NODE`
  also covers `_2`, `_3` and `_4`.
- `internal/enginefixture/cluster_versions_test.go`: `ParseVersions` ignores the new keys (they are not versions).

Done when `go test ./internal/kind ./internal/enginefixture ./internal/testutil/enginecontract` is green.

### 3. The choices and the checks matrix: `internal/ui/clusters/create_checks.go`, `create_form.go` (depends on 1)

```go
// imageChoice is one value of the Kubernetes field.
type imageChoice struct {
	label      string // "1.37.0", "From profile", "Cluster tool default"
	image      string // "" keeps the images of the profile
	kubernetes string // the version, "" for From profile and the tool default
}

// imageChoicesOf follows H2: table empty → one fixed choice (From profile when own, else the tool default);
// otherwise From profile first when own, then the table.
func imageChoicesOf(own bool, table []cluster.KubernetesImage) []imageChoice

// profileChoice gains: images []imageChoice (built in newCreateForm; own = p.GivesNodeImage() for a user
// profile, false for the default one).

// createForm gains: image int (index into choices[idx].images; reset by resetWorkers → renamed resetFields).
// effective() becomes profile().WithWorkers(f.workers).WithNodeImage(f.choice().images[f.image].image).

// variantsOf(c profileChoice) []cluster.Profile: for each worker count (0..MaxFormWorkers when editable,
// else the profile's own) and, inside it, each image choice; flattened.
// (c profileChoice) variantIndex(workers, image int) int — the one index reader, used by currentWarnings.
```

- `ProfileChecksMsg.Warnings` keeps the type `[][][]cluster.Warning`. The inner index is now the flattened
  (workers, image) index. `covers` compares against the new `variants()`.
- Update the test helpers (`checksOf` in `create_form_helpers_test.go`, the builders in `create_*_test.go`,
  `rootless_test.go`, `internal/app/cluster_create*_test.go`): build the inner list from `variantsOf`, never as a
  literal count. This is mechanical, and the compiler lists the sites.

Tests (`create_kubernetes_variants_test.go` new, `create_variants_test.go` adapted):
- Default profile on a tested Fake (`Caps.TestedVersions` and `KubernetesImages` set, 4 entries): 4 x 4 = 16
  variants, and variant (0, 0) deep-equals `DefaultProfile(caps, tool)` (H6).
- A user profile with an image on a tested Fake: 4 x 5 = 20 variants.
- A profile of 3 control planes: 1 x 5.
- An untested Fake: 4 x 1, so the existing behaviour is unchanged.
- Warnings follow the image. For a user profile with `registry.example.com/node:v1` (unpinned and foreign) the
  `From profile` variant has both image warnings and a table variant has none. On a tested tool, a no-image profile
  at its start value has no "A node has no image" warning (H3).
- An answer with 16 entries for a profile that needs 20 is dropped, and the button stays `Checking the profile...`.
- The socket table is read once for 2 profiles x 20 variants that publish a port (`useListeners` counter = 1).
- All existing form tests stay green (untested Fake: one image choice).

Done when `go test ./internal/ui/clusters ./internal/app` is green.

### 4. The Kubernetes field: `create_form.go`, `create_form_render.go` (depends on 3; question 1 for the wording)

- New stop `fieldKubernetes` between `fieldWorkers` and `fieldName` (H1).
- Reasons (Rule 130), named constants:
  - `reasonKubernetesUnknownTool = "Kubernetes versions are offered only when the version of the cluster tool can be read"`
  - `reasonKubernetesUntested = "Kubernetes versions are offered only for a tested version of the cluster tool"`
  - `reasonKubernetesOne = "There is only one Kubernetes version for this cluster tool"`

  `kubernetesStep() shortcut.Availability` checks, in this order: `prereq.Tool.Version == ""`, `!Tool.Tested(caps)`,
  `len(images) < 2`. The form keeps the `cluster.Tool` it was built with.
- `stepKubernetes(key)`: when greyed, `m.refuse(kubernetesStep())` (footer Warn). Otherwise `←` and `→` cycle
  through `images` (Rule 132), then `revalidate()` and `followFocus()`. No Cmd, no I/O.
- `handleFormKey` `left`/`right`: add `case fieldKubernetes: return m.stepKubernetes(...)`.
- Shortcuts: `←→` reads `Change version` (disabled by `kubernetesStep`) when the focus is on Kubernetes. The set
  of keys is the same in every state.
- Render `kubernetesLine()`, a Rule 132 field: `Kubernetes`, `IconSelect`, `›`, then the label in `textStyle`, with
  a dim `(1 of 4)` when there are several choices. When greyed: the value in `DimStyle`, plus a dim note line under
  the field with the reason, wrapped like `noteLines`. That note is what criterion 3 means by "with the reason". The
  footer Warn on a key press stays too. `formBody` gains a `kubernetes` index, and `focusLine` and the up and down
  hints (`Profile, Workers, Kubernetes and Name above`) follow it.
- Summary (from `effective()`): a `Kubernetes` entry after `Nodes`, before `Node image`, worded as in H7. The `Node
  image` entries are unchanged: they now show the chosen digest.

Tests (`create_form_kubernetes_test.go` new; adapt `create_form_render_test.go`, `_window_test.go`, `_help_test.go`,
`_footer_test.go`, `_submit_test.go`, `_open_test.go`):
- Tested Fake, default profile:
  - down from Workers reaches Kubernetes, which reads `1.37.0 (1 of 4)`;
  - `→` gives `1.36.4`, and three presses wrap back to `1.37.0`; `←` from `1.37.0` gives `1.34.11`;
  - `Update` returns a nil Cmd;
  - the summary reads `Kubernetes › 1.35.8` and `Node image › kindest/node:v1.35.8@sha256:...`.
- `Create` with 2 workers and `1.34.11`: the `confirmedCreation` profile is `[cp img, w img, w img]` with the
  1.34.11 image, and `choices[idx].profile` is deep-equal to before.
- `Create` at the start value deep-equals `DefaultProfile` (H6).
- User profile with an image: the field starts on `From profile`, and the summary says `from the profile` (H7). With
  the profile's image on the 1.36.4 entry it says `1.36.4, from the profile`. Choosing `1.37.0` overrides every node.
- A profile change resets the field (H5).
- Untested tool (`0.33.1`), default profile:
  - the field reads `Cluster tool default`, dimmed, with the note `reasonKubernetesUntested`;
  - `→` gives a footer Warn with that reason and leaves the value unchanged;
  - the header shows `←→ Change version` disabled;
  - `Create` still works (D14), and the confirmed node image is `""`;
  - with a profile image the field reads `From profile`, dimmed.
- Unreadable version (`""`): `reasonKubernetesUnknownTool`. A table with one entry: `reasonKubernetesOne`.
- `TestTheFormSaysEverythingWithoutColour` and `TestNoTextOfTheFormNamesTheTool` (G10) cover the new texts.
- The 80x24 window hints stay exact. The body grows by one line, or two with the note.

Done when `go test ./internal/ui/clusters` is green and a manual check passes: `mise run dev`, `:clusters`, `N` (the
field, the cycle, a profile with an image in a scratch context).

### 5. Help: `internal/ui/clusters/help.go` (depends on 4)

- "Creating a cluster" says:
  - the form lists the Kubernetes version;
  - the field offers the 4 versions published for the tested version of the cluster tool, newest first, each
    pinned by digest;
  - `From profile` keeps a profile's own image, and a version overrides every node without saving anything;
  - outside a tested version, the field is greyed and the cluster tool (or the profile) decides;
  - an image not yet on the machine is downloaded at creation.
- The default profile sentence: "with the newest Kubernetes version offered for the tested cluster tool".

Tests: `create_form_help_test.go` checks the sentences (`Kubernetes`, `From profile`, `pinned by digest`), G10, and
Rule 114.

Done when `go test ./internal/ui/clusters` is green.

### 6. Documentation and D253 (depends on 2, 4 and 5; question 1 for the wording)

- `docs-site/docs/reference/clusters.md`:
  - "What the form shows": a `Kubernetes` row; the four stops become five.
  - New subsection "Kubernetes version": the table of the 8 entries by tool version; the start value (H2, H3);
    `From profile`; the override of every node; the greyed case and its reasons; creation stays possible; the image
    download at creation (about 1 GB); kubectl supports one minor version of difference with the server, so an
    older cluster may need an older kubectl.
  - "The default profile": its image is the newest version offered.
  - "Tested versions": a link to the new subsection.
- `docs/architecture/clusters.md`:
  - "The default profile": `KubernetesImages`, `KubernetesImagesFor`, `WithNodeImage`, `GivesNodeImage`,
    `KubernetesOf`, and `NodeImages` derived in `internal/kind`;
  - "Creating a cluster: the form": the stop, the (workers, image) matrix, the reasons, the summary line;
  - the `clustertest` paragraph: `checkKubernetesImages`.
- `docs/testing/clusters.md`: a note "Tests and the Kubernetes version field (DEVDESK-1058, OC-97, D253)" with its
  line in Contents. After step 8, amend the contract note with the opt-in versions check.
- `docs/backlog.md`: D253 (above).
- `.claude/CLAUDE.md`, the `:clusters` line in the Project Overview: "`N` opens the creation form (profile, workers 0
  to 3 ..., Kubernetes version: the 4 published for the tested version of the cluster tool, newest first, greyed
  with its reason otherwise (D253), name, ...)".
- Test `internal/kind/docs_kubernetes_versions_test.go`, in `kind` so it can read the table: the page lists every
  `Version` of `kubernetesImages` under its tool version and says `From profile`. A bump that forgets the page
  fails. Outside the `Cluster tool` data, no sentence of the new subsection names the tool (reuse the word match of
  `docs_page_power_test.go`).

Done when `go test ./internal/kind -run Docs` is green, and `mkdocs build --strict` passes if it is available
locally (otherwise the CI docs job).

### 7. The versions check of the lab, offline part (depends on 2; parallel with 3 to 6; question 2)

- `internal/docker/apiserver_probe.go`: `ReadAPIServerVersion(ctx, id, kubeconfig string) (string, error)`.
  - It runs `exec <id> kubectl --kubeconfig <kubeconfig> get --raw /version` and returns `gitVersion` when it matches
    `^v\d+\.\d+\.\d+$`.
  - It uses the same validation of the ID and the kubeconfig as `ProbeAPIReady` (extract a shared helper), the same
    probe timeout, a bounded output and a constant argv.
  - It is used by the contract. A future nodes level may show it.
  - Unit tests use the fake runner: a good JSON answer, a bad `gitVersion`, oversized output, a non-zero exit, an
    unavailable engine and a bad ID, which builds nothing.
  - Check the engine argv guards (G1, G8): `exec` is already allowed for the probe.
- `internal/kind/versions_contract_test.go`: `TestContractClusterVersions`.
  - Call `requireEngine(t)` first, then skip unless `DEVDESK_CLUSTER_CONTRACT_IMAGES=all`. The skip reason names the
    flag.
  - It runs before the workers test, in file order: one real cluster at a time.
  - For each entry `i` of `KubernetesImagesFor(c.tool)`, a subtest `kubernetes-<version>`:
    - the request is `c.request("k<i>")` with `Profile = DefaultProfile(...).WithNodeImage(entry.Image)`, which is
      the form's own path;
    - create through `createRetrying`, recording nothing: the argv equals `create-one-node`'s and the stdin is
      covered offline;
    - the cluster is listed with a running control plane;
    - `ReadAPIServerVersion` on the control plane with the node kubeconfig returns `"v"+entry.Version`;
    - delete; the kubeconfig is gone and the sentinel still runs;
    - log the durations with `t.Logf`.
- `contract_support_test.go`: `clusterArgvRule` accepts the roles `k0` to `k3` for `create` and `delete`, with the
  stdin of the recorded request. `contract_rule_internal_test.go` covers `k1` with its stdin (accepted), `k1` with
  another stdin (refused) and `k9` (refused).
- `config_test.go`: `nativeConfig` of `DefaultProfile(...).WithNodeImage(img)` writes `img` on the one node. At
  index 0 its bytes equal `nativeConfig(DefaultProfile)` (H6, so the recorded fixtures do not move).
- `tools/engine-vms/contract.sh`: a `--all-node-images` flag, for `verify` of the cluster suite only (`record`
  refuses it).
  - It validates `KIND_<line>_NODE_2..4` with the same regex.
  - It pulls them by digest, qualified (`docker.io/<image>`), after the default image.
  - It passes `DEVDESK_CLUSTER_CONTRACT_IMAGES=all` to the test binary in the VM only.
  - It sets `test_timeout=200m`.
  - Update its usage text and `tools/engine-vms/README.md` (duration, disk: 4 node images per line).
- Guards:
  - `TestNothingOpensTheClusterContractGate` and `cluster_gate_files_test.go` also forbid the new variable in any
    task, workflow or file other than `contract.sh`;
  - `script_cluster_test.go` checks the flag's pulls and that `record` refuses the flag;
  - `TestClusterContractScenariosSpellNoArgumentOfTheTool` passes on the new file.

Done when `go test ./internal/kind ./internal/docker ./internal/testutil/enginecontract` is green (the contract
skips without the gate) and `mise run lint` passes.

### 8. Lab run (criterion 6): run by the orchestrator with the user's access (depends on 7)

Preconditions: the Incus host with the `dd-docker` and `dd-podman` VMs of `tools/engine-vms` (clean snapshots) and
the user's access, as in `tools/engine-vms/README.md`. Check the free disk in a VM first: 4 node images of about
1 GB each, plus the engine store. Never export the gate variables.

```bash
DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind n  --engine docker --all-node-images
DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind n  --engine podman --all-node-images
DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind n1 --engine docker --all-node-images
DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract -- kind n1 --engine podman --all-node-images
```

- In the log of each run, every `kubernetes-<version>` subtest must PASS, not SKIP (the 4 per line), and each must
  show the server version it read. A green run that skipped proves nothing.
- The regular one-node and workers scenarios must still compare against their fixtures (no fixture changes).
- Write `docs/measurements/2026-12-<dd>-cluster-kubernetes-versions.md`: per configuration and version, the
  creation and deletion durations, the attempts, and the server version read.
- What needs a human: access to the Incus host, the four runs (about 20 to 30 min each), reading the logs, and
  deciding what to do if a version fails twice. Record it as a limit in the measurement and in D253. Do not remove
  the entry without the user's decision (criterion 1 promises 4).

Done when all four runs pass every version and the measurement is committed. Then amend the contract note in
`docs/testing/clusters.md`.

---

## Files touched

- `internal/cluster`: `kubernetes_images.go` (new), `capabilities.go`, `clustertest/conformance.go`, and the tests
  `kubernetes_images_test.go` and `clustertest/conformance_test.go`.
- `internal/kind`:
  - production: `capabilities.go`, `backend.go`;
  - tests: `node_images_test.go`, `config_test.go`, `versions_contract_test.go` (new), `contract_support_test.go`,
    `contract_rule_internal_test.go`, `contract_gate_test.go`, `docs_kubernetes_versions_test.go` (new).
- `internal/docker`: `apiserver_probe.go` and its test.
- `internal/ui/clusters`: `create_form.go`, `create_form_render.go`, `create_checks.go`, `help.go`, the new tests
  `create_kubernetes_variants_test.go` and `create_form_kubernetes_test.go`, and the `create_*_test.go` helpers.
  Also `internal/app/cluster_create*_test.go`.
- `internal/testutil/enginecontract`: `script_cluster_test.go`, `cluster_gate_files_test.go`.
  `internal/enginefixture/cluster_versions_test.go`.
- `tools/engine-vms/versions.env`, `contract.sh`, `README.md`.
- Docs: `docs-site/docs/reference/clusters.md`, `docs/architecture/clusters.md`, `docs/architecture/network.md` (the
  contract pulls), `docs/testing/clusters.md`, `docs/backlog.md`, `.claude/CLAUDE.md`, and `docs/measurements/...`
  (step 8).
- No change in `internal/config` (profiles already carry images) and none in `nativeConfig` (it already writes each
  node's image).

## Risks and irreversible points

- **Test churn of the variants matrix:** the inner list grows from 4 to 16 or 20 per profile. Builders must derive
  it from `variantsOf`. It is done in step 3, before any visible change, on an untested Fake, so a regression shows
  on the old behaviour.
- **Behaviour change for user profiles without an image on a tested tool (H3):** they are now pinned. The Kubernetes
  version is identical today (newest = tool default in both releases), but this is stated in D253 and on the page.
- **Node image compatibility across tool releases:** the release notes refuse it, so the table never offers another
  release's images. A bump of the tool must edit `versions.env`, `kubernetesImages` and the page together. Three
  tests fail otherwise.
- **Lab cost and flakiness:** 16 creations, about 1 GB per image pulled at each pass, and the kubeadm retry
  signature measured on the default image only. An older Kubernetes may fail differently. If a version fails twice,
  record nothing, report it, and do not widen `createRetrying` blindly. Disk on the 3 GiB VMs is unmeasured.
- **kubectl skew for the user:** a 1.33 or 1.34 cluster with a 1.37 kubectl is outside the supported skew. That is
  documentation only: DevDesk never runs the user's kubectl.
- **Production code used only by the contract** (`ReadAPIServerVersion`): small, it shares the probe's validation,
  and it is a likely future reader (nodes level). The alternative, comparing the node container's image digest
  through the engine, proves the image but not the running Kubernetes version.
- **Irreversible:** nothing in the product (nothing saved, no migration, the table can change at each bump). The
  digests are public data checked against the release notes on 2026-12-27.
