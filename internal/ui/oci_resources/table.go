package ociresources

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/imageupdate"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/registryalias"
	"github.com/anthnel/devdesk/internal/ui/sigcol"
	"github.com/anthnel/devdesk/internal/ui/theme"
	"github.com/anthnel/devdesk/internal/ui/updatecol"
)

// imageRow is one line of the Images tab: the image, plus everything the row
// says about it that does not live on the image — the cached scan counts,
// whether a scan is running or the last one failed, and the alias-substituted
// name.
//
// The columns are built once, in New, so their Cell functions cannot reach back
// into the model for any of that. Carrying it on the row instead is what keeps
// the sort honest: the C column orders by the same number it prints, where the
// old comparator looked the entry up a second time.
type imageRow struct {
	Image       docker.Image
	DisplayName string
	RawName     string
	Entry       cache.ImageScanEntry
	Scanned     bool
	// Activity is what the activity column says: running, queued or failed,
	// resolved by rowActivity. It carries no animation phase; the table reads
	// that at render.
	Activity components.RowActivity
	// ScanRunning and PullRunning are true while that operation runs now. A
	// pull covers an image already local as well as a placeholder row
	// synthesized for one that is not (Image stays zero-valued until
	// fetchImages() replaces it).
	ScanRunning bool
	PullRunning bool
	// Update is whether a newer image exists in its registry (§3.88).
	Update imageupdate.Status
	// Signature is what the signature check found on the local digest (§3.82).
	Signature sigcol.State
	// Used is how many containers, stopped ones included, were created from the image,
	// read from the usage snapshot the view holds for `D` (OC-25); UsedKnown is false
	// when the snapshot could not say (never read, or the last read failed), and the
	// cell is then a dash, never a zero (OC-39, DEVDESK-850).
	Used      int
	UsedKnown bool
	// Created is when the image was built, zero when the engine gave no date or one
	// that cannot be read.
	Created time.Time
}

// imageColumnName is the column the tab opens sorted by (column 0 is the
// activity indicator).
const imageColumnName = 2

// secretsColumnWidth is the Secrets column, at the width the workspaces list
// gives it. It does not sort, same as there: `datatable` reserves two extra
// cells for a sortable column's arrow, which is expensive for a glyph.
const secretsColumnWidth = 7

// misconfigColumnWidth is five cells: "CFG" costs three and a sortable header
// asks for width(Title)+2, while the value costs four at worst — three digits
// and the "?" that says the count is partial.
const misconfigColumnWidth = 5

// secrets is the row's verdict — unknown as long as the image has not been
// scanned, and also unknown for a scan that had no secrets stage.
func (r imageRow) secrets() theme.SecretsState {
	return theme.SecretsVerdict(r.Entry.Sensitive, r.Scanned)
}

// misconfig is the row's misconfiguration verdict, computed the way the
// workspaces list and the security inventory compute theirs.
//
// An image has misconfigurations to find: `trivy image --scanners misconfig`
// reads the Dockerfile instructions baked into the layers, which is why this
// column is not repository-only the way the CI grade is.
func (r imageRow) misconfig() theme.MisconfigState {
	return theme.MisconfigVerdict(r.Entry.Misconfig != nil, r.Scanned, r.Entry.Misconfig.Total())
}

// misconfigColumn is the misconfiguration count. It exists only when
// scan.categories.misconfig is on — off, it would be a dash on every row — and
// it sits after the four CVE counters, before Scanned, which is where the
// workspaces list and the security inventory put theirs.
func misconfigColumn() datatable.Column[imageRow] {
	return datatable.Column[imageRow]{
		Title: "CFG", Sizing: datatable.SizingFixed, MinWidth: misconfigColumnWidth,
		Cell: func(r imageRow) string {
			return theme.MisconfigCell(r.misconfig(), r.Entry.Misconfig.Total(), r.Entry.Misconfig.UnrenderedCount() > 0)
		},
		Style: func(r imageRow) lipgloss.Style {
			return theme.MisconfigStyle(r.misconfig(), r.Entry.Misconfig.WorstSeverity())
		},
		Less: func(a, b imageRow) bool { return a.Entry.Misconfig.Total() < b.Entry.Misconfig.Total() },
	}
}

// cveColumn builds one of the four severity count columns.
//
// severity names the column's level for the colour, spelled as the scanners
// spell it — the title here is a single letter, which is no basis for deciding
// what colour a count is.
func cveColumn(title, severity string, get func(cache.ImageScanEntry) int) datatable.Column[imageRow] {
	return datatable.Column[imageRow]{
		Title: title, Sizing: datatable.SizingFixed, MinWidth: 4,
		Cell: func(r imageRow) string { return formatCVECount(get(r.Entry), r.Scanned) },
		// A zero is dim, like an unscanned image: four coloured zeroes on a
		// clean image would read as four findings.
		Style: func(r imageRow) lipgloss.Style {
			if !r.Scanned || get(r.Entry) == 0 {
				return theme.DimStyle
			}
			return theme.SeverityTextStyle(severity)
		},
		Less: func(a, b imageRow) bool { return get(a.Entry) < get(b.Entry) },
	}
}

// scannedStyle dims the scan state while it is unknown or running; the
// failure itself lives in the activity column.
func scannedStyle(r imageRow) lipgloss.Style {
	switch {
	case r.ScanRunning, !r.Scanned:
		return theme.DimStyle
	}
	// No opinion here: the table sets the theme's text color.
	return lipgloss.NewStyle()
}

// scannedCell reports the scan state: "scanning" while one runs, otherwise how
// long ago the last scan succeeded.
func scannedCell(r imageRow) string {
	switch {
	case r.ScanRunning:
		return "scanning"
	case r.Scanned:
		return timeAgo(r.Entry.ScannedAt)
	}
	return "-"
}

// untaggedStyle dims the text of a `<none>:<none>` row, through Style and never through a
// styled cell (Rule 122); a tagged row has no opinion, the table sets the text color.
func untaggedStyle(r imageRow) lipgloss.Style {
	if isDangling(r.Image) {
		return theme.DimStyle
	}
	return lipgloss.NewStyle()
}

// dimUnlessKnown is the Style of a Used or Created cell: dim when the row is untagged or
// when the cell says nothing (`-`, and the `0` of an image nobody uses), so that a value
// that is there stands out from one that is not (Rule 122: through Style, never in the cell).
func dimUnlessKnown(empty func(imageRow) bool) func(imageRow) lipgloss.Style {
	return func(r imageRow) lipgloss.Style {
		if empty(r) {
			return theme.DimStyle
		}
		return untaggedStyle(r)
	}
}

// usedCell is the Used cell: the count, a known zero as 0, and a dash when the usage is
// unknown (never 0, which would say nobody uses an image whose users could not be read).
func usedCell(r imageRow) string {
	if !r.UsedKnown {
		return "-"
	}
	return fmt.Sprintf("%d", r.Used)
}

// imageCreated reads the `CreatedAt` of `image ls --format`, "2026-02-07 12:14:13 +0100
// CET" on docker and the same shape on podman (the CreatedAt of its ps, which the recorded
// fixtures carry; no image ls fixture holds one yet). A date that does not read is no date:
// the cell shows a dash rather than the engine's text.
func imageCreated(createdAt string) time.Time {
	for _, layout := range []string{"2006-01-02 15:04:05 -0700 MST", "2006-01-02 15:04:05 -0700"} {
		if t, err := time.Parse(layout, strings.TrimSpace(createdAt)); err == nil {
			return t
		}
	}
	return time.Time{}
}

// imageColumns describes the Images tab. ID is the only column that neither
// sorts nor searches — twelve hex characters are not something anyone orders or
// looks for.
func imageColumns(withMisconfig bool) []datatable.Column[imageRow] {
	cols := []datatable.Column[imageRow]{
		// The activity column (Rule 125): untitled, no Less nor Search. At rest
		// it shows the image icon.
		datatable.IndicatorColumn(
			func(r imageRow) indicator.State { return r.Activity.State },
			func(imageRow) string { return theme.IconDocker },
			func(imageRow) lipgloss.Style { return theme.IconStyle(theme.IconRoleImage) },
		),
		{
			Title: "ID", Sizing: datatable.SizingFixed, MinWidth: 14,
			Cell: func(r imageRow) string {
				if r.PullRunning {
					return "pulling"
				}
				return shortID(r.Image.ID)
			},
			Style: func(r imageRow) lipgloss.Style {
				if r.PullRunning {
					// In progress, no verdict yet — same treatment scannedStyle
					// gives a running scan.
					return theme.DimStyle
				}
				return untaggedStyle(r)
			},
		},
		{
			Title: "Name", Sizing: datatable.SizingContent,
			MinWidth: 20, MaxWidth: 48, Flex: 1, TruncateHead: true,
			Cell:  func(r imageRow) string { return r.DisplayName },
			Style: untaggedStyle,
			Less:  func(a, b imageRow) bool { return strings.ToLower(a.RawName) < strings.ToLower(b.RawName) },
			// Both names. The filter has always matched the repository and tag
			// docker reports; the alias the row actually shows was not
			// searchable, which is a small thing that reads as a bug when the
			// column says one name and the query wants the other.
			Search: func(r imageRow) string { return r.DisplayName + " " + r.RawName },
		},
		updatecol.Column(false, func(r imageRow) imageupdate.Status { return r.Update }),
		sigcol.Column(func(r imageRow) sigcol.State { return r.Signature }),
		{
			Title: "Disk Usage", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 12,
			Cell:  func(r imageRow) string { return formatBytes(r.Image.UniqueSize) },
			Style: untaggedStyle,
			Less:  func(a, b imageRow) bool { return a.Image.UniqueSize < b.Image.UniqueSize },
		},
		{
			Title: "Content Size", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 14,
			Cell:  func(r imageRow) string { return formatBytes(r.Image.Size) },
			Style: untaggedStyle,
			Less:  func(a, b imageRow) bool { return a.Image.Size < b.Image.Size },
		},
		{
			Title: "Secrets", Sizing: datatable.SizingFixed, MinWidth: secretsColumnWidth,
			Cell:  func(r imageRow) string { return theme.SecretsIcon(r.secrets()) },
			Style: func(r imageRow) lipgloss.Style { return theme.SecretsStyle(r.secrets()) },
		},
		cveColumn("C", "CRITICAL", func(e cache.ImageScanEntry) int { return e.Critical }),
		cveColumn("H", "HIGH", func(e cache.ImageScanEntry) int { return e.High }),
		cveColumn("M", "MEDIUM", func(e cache.ImageScanEntry) int { return e.Medium }),
		cveColumn("L", "LOW", func(e cache.ImageScanEntry) int { return e.Low }),
	}
	if withMisconfig {
		cols = append(cols, misconfigColumn())
	}
	// Used and Created close the row, Created last: the datatable drops the rightmost
	// Optional column first, so they are the first to give way on a narrow terminal,
	// before any column that was there already (OC-39).
	return append(cols,
		datatable.Column[imageRow]{
			Title: "Scanned", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 14,
			Cell:  scannedCell,
			Style: scannedStyle,
			Less:  func(a, b imageRow) bool { return a.Entry.ScannedAt.Before(b.Entry.ScannedAt) },
		},
		datatable.Column[imageRow]{
			Title: "Used", Sizing: datatable.SizingFixed, Optional: true, MinWidth: usedColumnWidth,
			Cell:  usedCell,
			Style: dimUnlessKnown(func(r imageRow) bool { return !r.UsedKnown || r.Used == 0 }),
			// An unknown count sorts below a known zero: it is not a number.
			Less: func(a, b imageRow) bool { return usedKey(a) < usedKey(b) },
		},
		datatable.Column[imageRow]{
			Title: "Created", Sizing: datatable.SizingFixed, Optional: true, MinWidth: createdColumnWidth,
			Cell:  func(r imageRow) string { return timeAgo(r.Created) },
			Style: dimUnlessKnown(func(r imageRow) bool { return r.Created.IsZero() }),
			Less:  func(a, b imageRow) bool { return a.Created.Before(b.Created) },
		},
	)
}

// usedColumnWidth holds the header and its sort arrow ("Used ▲"); a count of up to
// three digits fits, and is never cut to "1…".
const usedColumnWidth = 7

// createdColumnWidth holds the longest age TimeAgo says ("29 days ago").
const createdColumnWidth = 12

// usedKey orders the Used column: an unknown count before every known one.
func usedKey(r imageRow) int {
	if !r.UsedKnown {
		return -1
	}
	return r.Used
}

// imageRows decorates the image list with the scan state the table shows,
// plus a placeholder row for any pull in flight whose image is not local yet.
func (m *Model) imageRows() []imageRow {
	aliases := registryalias.From(m.registries)
	pulling := m.pullingNames()

	seen := make(map[string]bool, len(m.images))
	rows := make([]imageRow, 0, len(m.images))
	for _, img := range m.images {
		raw := img.Name()
		seen[raw] = true
		entry, scanned := scanEntryFor(m.scanCache, img)
		users, usedKnown := m.usage.ImageUsers(img.ID)
		row := imageRow{
			Image:       img,
			DisplayName: docker.ApplyAliases(raw, aliases),
			RawName:     raw,
			Entry:       entry,
			Scanned:     scanned,
			ScanRunning: m.scanRunningRow(img),
			PullRunning: m.pullRunning(raw),
			Update:      m.imageUpdate(img),
			Signature:   m.imageSignature(img),
			Used:        len(users),
			UsedKnown:   usedKnown,
			Created:     imageCreated(img.CreatedAt),
		}
		row.Activity = m.rowActivity(row)
		rows = append(rows, row)
	}
	// An image pulled for the first time has no local row to spin yet — this
	// is the common case when pulling from the registry browser, so it gets
	// a placeholder rather than staying invisible until the pull completes.
	for name := range pulling {
		if seen[name] {
			continue
		}
		row := imageRow{
			DisplayName: docker.ApplyAliases(name, aliases),
			RawName:     name,
			ScanRunning: m.scanRunning(name),
			PullRunning: m.pullRunning(name),
		}
		row.Activity = m.rowActivity(row)
		rows = append(rows, row)
	}
	return rows
}

// imageUpdate is the Update cell of an image (§3.88). An untagged image names
// nothing to ask about; one without a registry digest was built or loaded here,
// and is never sent to a registry (pulledImageRefs).
func (m *Model) imageUpdate(img docker.Image) imageupdate.Status {
	switch {
	case img.Tag == "" || img.Tag == "<none>":
		return imageupdate.Status{}
	case len(img.RepoDigests) == 0:
		return imageupdate.Status{Kind: imageupdate.LocalBuild}
	}
	return m.updates.Status(img.Name(), img.RepoDigests, imageupdate.LocalBuild)
}

// formatBytes formats bytes into human-readable string
func formatBytes(b int64) string {
	switch {
	case b >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(b)/1e9)
	case b >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(b)/1e6)
	case b >= 1e3:
		return fmt.Sprintf("%.1f kB", float64(b)/1e3)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

// formatCVECount formats a CVE count for display, returns "-" if not scanned
func formatCVECount(count int, scanned bool) string {
	if !scanned {
		return "-"
	}
	return fmt.Sprintf("%d", count)
}

// updateImageTable rebuilds the image table rows.
//
// Every caller reaches here after changing something the row shows — a scan
// started, finished, or the list came back — so the decoration is recomputed
// wholesale rather than patched in place.
func (m *Model) updateImageTable() {
	m.imageTable.SetItems(m.imageRows())
	m.imageTable.SetHeight(m.tableHeight())
}

// restColumn is the activity column of the tables without a rest icon: an
// untitled cell that is empty while the row is idle (Rule 125).
func restColumn[T any]() datatable.Column[T] {
	return datatable.IndicatorColumn(func(T) indicator.State { return indicator.Idle }, nil, nil)
}

// networkColumns describes the Networks tab. Neither this table nor the volumes
// one sorts or filters today, so no Less and no Search: `/` and `.` stay inert
// rather than being wired to a bar this view's footer does not render.
func networkColumns() []datatable.Column[docker.Network] {
	return []datatable.Column[docker.Network]{
		restColumn[docker.Network](),
		{Title: "ID", Sizing: datatable.SizingFixed, MinWidth: 14, Cell: func(n docker.Network) string { return shortID(n.ID) }},
		{Title: "Name", Sizing: datatable.SizingContent, MinWidth: 20, Flex: 1, Cell: func(n docker.Network) string { return n.Name }},
		{Title: "Driver", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 12, Cell: func(n docker.Network) string { return n.Driver }},
		{Title: "Scope", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 10, Cell: func(n docker.Network) string { return n.Scope }},
	}
}

// volumeRow is one line of the Volumes tab: the volume, decorated with the names of the
// containers that mount it, read from the usage snapshot the view holds for `D` (OC-25).
// Users is empty when nobody mounts the volume and when the usage is unknown: the cell
// cannot tell the two apart, J can.
type volumeRow struct {
	docker.Volume
	Users []string
	// Size is the size `system df -v` gave, in bytes, and SizeKnown says it gave one: an
	// empty volume is a known zero, a volume nobody measured is unknown (OC-45).
	Size      int64
	SizeKnown bool
}

// volumeColumns describes the Volumes tab. Used by and Created sit between Driver and
// Mountpoint and are optional like Mountpoint. The datatable drops the rightmost Optional
// column first, which would be Mountpoint, and Created and Used by would then go before Name
// or Driver are cut: Mountpoint is marked DropFirst so that it is the first to give way, then
// Created, then Used by (OC-43, OC-44).
func volumeColumns() []datatable.Column[volumeRow] {
	return []datatable.Column[volumeRow]{
		restColumn[volumeRow](),
		{Title: "Name", Sizing: datatable.SizingContent, MinWidth: 20, Cell: func(v volumeRow) string { return v.Name }},
		{Title: "Driver", Sizing: datatable.SizingFixed, MinWidth: 12, Cell: func(v volumeRow) string { return v.Driver }},
		{
			Title: "Size", Sizing: datatable.SizingFixed, Optional: true, MinWidth: sizeColumnWidth,
			Cell: volumeSizeCell,
			Style: func(v volumeRow) lipgloss.Style {
				if !v.SizeKnown {
					return theme.DimStyle
				}
				return lipgloss.NewStyle()
			},
		},
		{
			Title: "Used by", Sizing: datatable.SizingFixed, Optional: true, MinWidth: usedByColumnWidth,
			Cell: usedByCell,
			// A dash says nothing: dim it so a name stands out (Rule 122, through Style).
			Style: func(v volumeRow) lipgloss.Style {
				if len(v.Users) == 0 {
					return theme.DimStyle
				}
				return lipgloss.NewStyle()
			},
		},
		{
			Title: "Created", Sizing: datatable.SizingFixed, Optional: true, MinWidth: createdColumnWidth,
			Cell: func(v volumeRow) string { return timeAgo(volumeCreated(v.Created)) },
			Style: func(v volumeRow) lipgloss.Style {
				if volumeCreated(v.Created).IsZero() {
					return theme.DimStyle
				}
				return lipgloss.NewStyle()
			},
		},
		{Title: "Mountpoint", Sizing: datatable.SizingContent, Optional: true, DropFirst: true, TruncateHead: true, MinWidth: 20, Flex: 1, Cell: func(v volumeRow) string { return v.Mountpoint }},
	}
}

// volumeCreated reads the creation date `volume ls` printed: RFC 3339 (with or without a
// fraction) or Go's own time layout, which a template prints. Docker prints none (its
// template has no such field) and a text that does not read is no date: the cell shows a dash
// rather than the engine's words, and the zero time is not "now" (OC-44). The layouts are
// expected ones, not recorded (DEVDESK-962).
func volumeCreated(text string) time.Time {
	text = strings.TrimSpace(text)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999 -0700 MST", "2006-01-02 15:04:05.999999999 -0700"} {
		if t, err := time.Parse(layout, text); err == nil {
			return t
		}
	}
	return time.Time{}
}

// sizeColumnWidth holds the widest size formatBytes draws (`1023.9 GB`).
const sizeColumnWidth = 10

// usedByColumnWidth holds "Used by" and a name with its `+N` (`postgres-primary +12`).
const usedByColumnWidth = 20

// volumeRows decorates the volume list with the containers that mount each volume. An
// unknown usage decorates nothing.
func (m *Model) volumeRows() []volumeRow {
	rows := make([]volumeRow, 0, len(m.volumes))
	for _, v := range m.volumes {
		users, _ := m.usage.VolumeUsers(v.Name)
		size, known := m.volumeSizes[v.Name]
		rows = append(rows, volumeRow{Volume: v, Users: users, Size: size, SizeKnown: known})
	}
	return rows
}

// updateVolumeTable rebuilds the volume table rows, after the list or the usage changed.
func (m *Model) updateVolumeTable() {
	m.volumeTable.SetItems(m.volumeRows())
	m.volumeTable.SetHeight(m.tableHeight())
}

// shortID truncates a Docker ID to the twelve characters the CLI shows.
func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// registryRow is one line of the Registries tab.
//
// The tab shows two populations in one table — the configured entries at the
// top level, and one group's discovered members after `→` — and datatable is
// generic over a single T, so the row type has to carry both. explorerRow
// exists for the same reason.
//
// config is the index into Model.registries the row stands for, and -1 for a
// discovered member: a member is not a config entry, has no alias of its own to
// edit and no credentials but its group's, so every action on the tab has to be
// able to tell the two apart. Carrying it on the row is also what lets the
// cursor be resolved without indexing m.registries by row number, which is
// correct today only because this table neither sorts nor filters.
type registryRow struct {
	alias   string
	url     string
	kind    string
	auth    string
	logged  string
	members string
	// refreshing is set when the row is built (Rule 110): a discovery runs for
	// this group, and the activity column says so.
	refreshing bool
	// membersRefused is set when the row is built (Rule 110): the manager
	// refused to list this group's members and no later listing superseded it.
	membersRefused bool
	config         int
}

// registryColumns describes the Registries tab. Nothing sorts or searches: the
// list is the order the config declares, which is the order the user wrote.
func registryColumns() []datatable.Column[registryRow] {
	return []datatable.Column[registryRow]{
		datatable.IndicatorColumn(func(r registryRow) indicator.State {
			if r.refreshing {
				return indicator.Running
			}
			return indicator.Idle
		}, nil, nil),
		{Title: "Alias", Sizing: datatable.SizingContent, MinWidth: 16, Cell: func(r registryRow) string { return r.alias }},
		{Title: "URL", Sizing: datatable.SizingContent, TruncateHead: true, MinWidth: 20, Flex: 1, Cell: func(r registryRow) string { return r.url }},
		{Title: "Kind", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 10, Cell: func(r registryRow) string { return r.kind }},
		{Title: "Auth", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 12, Cell: func(r registryRow) string { return r.auth }}, // holds "credentials"
		{Title: "Logged", Sizing: datatable.SizingFixed, MinWidth: 8, Cell: func(r registryRow) string { return r.logged }},
		// The floor holds "12 · 30 days ago", so the column is shown from the width
		// it always was (100): it is the rightmost Optional column and the first
		// dropped, so a higher floor would take it from every group, not only from
		// the refused ones. SizingContent lets the longest refusal text,
		// "denied · 99 known · 29 days ago", show whole once the terminal has room
		// (from 115 columns); below that it is cut at the end and "denied" still reads.
		{Title: "Members", Sizing: datatable.SizingContent, Optional: true, MinWidth: 16, Cell: func(r registryRow) string { return r.members },
			Style: func(r registryRow) lipgloss.Style {
				switch {
				case r.refreshing:
					return theme.DimStyle
				case r.membersRefused:
					return lipgloss.NewStyle().Foreground(theme.ColorFooterWarn)
				}
				return lipgloss.NewStyle()
			}}, // holds "12 · 30 days ago"
	}
}

// registryRef is what an entry is displayed as: its address, not its URL.
//
// The prefix has to be on screen or the tab says nothing useful — one line per
// proxy is one host repeated, and a group's members all answer to the same host
// too (§3.18). Joined with a slash because that is exactly the head of the pull
// reference: `docker pull nexus.example.com/dhi-io-proxy/eclipse-temurin:21`.
// Plain text only — Rule 122.
func registryRef(url, repoPrefix string) string {
	if repoPrefix == "" {
		return url
	}
	return strings.TrimSuffix(url, "/") + "/" + repoPrefix
}

// membersCell reports what the last discovery for a group found, and when.
//
// The "when" is not decoration: a cache with no visible age is worse than the
// re-detection it replaced, because it looks current whatever it holds
// (§3.8, decision 3). Plain text only — Rule 122.
func (m *Model) membersCell(reg config.RegistryItem) string {
	if reg.Kind != config.KindGroup {
		return ""
	}
	if m.refreshingGroups[reg.Slug] {
		// Static text: the row's dot is the animation (Rule 122).
		return "refreshing"
	}
	if v, ok := m.groupRefusal(reg.Slug); ok {
		return refusedMembersCell(v)
	}
	entry, ok := m.groupCache[reg.Slug]
	if !ok {
		return "never" // declared a group, never asked
	}
	return fmt.Sprintf("%d · %s", len(entry.Members), timeAgo(entry.DiscoveredAt))
}

// loggedCell reports the login status for a registry URL, and says it
// differently when the secret is inline in the engine's auth file (§3.68).
//
// Not a column of its own: under Docker Desktop a "store" column would read
// `desktop` on every row. The warning only appears where there is something
// to see.
func (m *Model) loggedCell(mode, url string) string {
	if !config.UsesCredentials(mode) {
		return "-"
	}
	switch m.registryLoginStatus[url] {
	case docker.LoginHelper:
		return theme.IconOK
	case docker.LoginInline:
		return theme.IconWarning
	default:
		return theme.IconError
	}
}

// drilledGroup returns the group the tab has entered, or nil at the top level.
func (m *Model) drilledGroup() *config.RegistryItem {
	if m.registryGroupSlug == "" {
		return nil
	}
	for i := range m.registries {
		if m.registries[i].Slug == m.registryGroupSlug {
			return &m.registries[i]
		}
	}
	return nil
}

func (m *Model) updateRegistryTable() {
	if group := m.drilledGroup(); group != nil {
		m.updateGroupMemberTable(*group)
		return
	}
	rows := make([]registryRow, 0, len(m.registries))
	for i, reg := range m.registries {
		_, refused := m.groupRefusal(reg.Slug)
		rows = append(rows, registryRow{
			alias:      reg.Alias,
			url:        registryRef(reg.URL, reg.RepoPrefix),
			kind:       reg.Kind,
			auth:       reg.AuthMode,
			logged:     m.loggedCell(reg.AuthMode, reg.URL),
			members:    m.membersCell(reg),
			refreshing: reg.Kind == config.KindGroup && m.refreshingGroups[reg.Slug],
			// A refusal is only ever recorded for a group; the kind check keeps a
			// stray slug from flagging another row.
			membersRefused: reg.Kind == config.KindGroup && refused,
			config:         i,
		})
	}
	m.setRegistryRows(rows)
}

// updateGroupMemberTable fills the table with one group's discovered members.
//
// A member is not a config entry: it has no alias of its own to edit, its
// credentials are the group's, and it is what the cache holds — so the columns
// say `inherit`, carry no member count, and the row points at no config entry.
//
// The entries declared by hand under the group (Parent == its slug) are listed
// after the discovered ones, minus any the cache already holds: a group whose
// members the manager refuses to list is still made of what the user declared
// (DEVDESK-510). They keep their own auth mode, being config entries.
func (m *Model) updateGroupMemberTable(group config.RegistryItem) {
	entry := m.groupCache[group.Slug]
	rows := make([]registryRow, 0, len(entry.Members))
	seen := make(map[string]bool, len(entry.Members))
	for _, member := range entry.Members {
		ref := registryRef(member.URL, member.RepoPrefix)
		seen[ref] = true
		rows = append(rows, registryRow{
			alias:  member.Alias,
			url:    ref,
			kind:   "member",
			auth:   config.AuthInherit,
			logged: m.loggedCell(group.AuthMode, group.URL),
			config: -1,
		})
	}
	for _, reg := range m.registries {
		ref := registryRef(reg.URL, reg.RepoPrefix)
		if reg.Parent != group.Slug || seen[ref] {
			continue
		}
		seen[ref] = true
		// An `inherit` entry is logged in through its group, like a discovered one.
		loginURL := reg.URL
		if reg.AuthMode == config.AuthInherit {
			loginURL = group.URL
		}
		rows = append(rows, registryRow{
			alias:  reg.Alias,
			url:    ref,
			kind:   "member",
			auth:   reg.AuthMode,
			logged: m.loggedCell(config.ResolveAuthMode(reg, &group), loginURL),
			config: -1,
		})
	}
	m.setRegistryRows(rows)
}

func (m *Model) setRegistryRows(rows []registryRow) {
	m.registryTable.SetItems(rows)
	m.registryTable.Resize(m.width, m.tableHeight())
}
