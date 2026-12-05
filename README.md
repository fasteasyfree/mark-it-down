# Mark It Down

A reliable, human-inspectable markdown document store in the filesystem,
with a word-processing-style editor, version history, tags, multi-user
safe locking, export (Markdown / HTML / PDF) and a scheduled-jobs
management surface.

## Build

```sh
go build -o markitdown ./cmd/server
```

## Run (development)

```sh
./markitdown -config conf/config.json
```

Options:

- `-config <path>` — path to the config file (default `conf/config.json`).
- `-developer-mode` / `-d` — run in developer mode; a banner is printed at
  the console and recorded in the system log so the running process is
  unambiguous.
- `-h` / `-?` — print the available options and exit.

## Deploy (test build)

`../deploy/` — a sibling folder of this repository — holds the isolated test
build: its own binary (`markitdown`), config (`conf/config.json`), library
folder, database, and a synced `web/` copy. Nothing editor- or web-related is
edited directly in `deploy/`; `web/` is always the source of truth.

Sync + rebuild from the main repository root:

```sh
./scripts/sync-deploy.sh
```

Run it from the `deploy/` directory:

```sh
cd ../deploy && ./markitdown -config conf/config.json
```

## Configuration

See `conf/config.example.json` for the full, commented-out reference. The
main keys:

- `libraryFolder`, `webRoot`, `listenAddr` — paths and bind address
  (relative paths resolve against the application root). `cacheDb` is
  deprecated and ignored — the cache subsystem is unwired pending a future
  performance phase.
- `authMode` — `dev` (injects claims from `devTestAccounts`) or `iis`
  (trusted reverse-proxy headers injected by IIS; roles from
  `expectedGroups` + the `iisAuth` block — see `docs/iis-proxy.md`). Both
  modes refuse non-localhost binds: the app is meant to sit behind a
  same-host proxy.
- `jobIntervalsSeconds` — scanner/lock-reaper/temp-sweeper/link-cleanup/
  log-purging/deleted-purge cadences (0 disables a job). The removed
  `reconciler` and `cacheRebuilder` keys are tolerated on load and ignored.
- `importScanIntervalSeconds` — importer cadence; **absent** defaults to 60,
  an explicit `0` disables the importer (toggleable live from the management
  page), a positive value sets the interval.
- `templateDirectory` / `defaultTemplate` — where markdown templates are
  stored (default `templates`) and which template is preselected when
  creating a new document (default: Blank).
- `rayomdPath` — rayomd executable used for PDF export (default
  `utilities/rayomd`). The PDF download option is hidden when it is not
  present/executable.
- `logLevel`, `logDirectory`, `logRetentionDays`, `importFolder`,
  `importScanIntervalSeconds`, `lockTTLSeconds`,
  `lockConfirmTimeoutSeconds`, `maxVersionsPerDocument`,
  `tempFileMaxAgeSeconds`, `tags`, `preApprovedTags`, `enableHotReload`,
  `systemTagsFile` (default `tags.txt`), `mandatoryTags` (default `[]`).
  `maxSupplementaryMiB` — cap on one supplementary-file upload in MiB
  (default 25 MiB; 1–100 MiB).
- `deletedDocumentsRetentionDays` — how long a trashed document is kept in
  `__DELETED__` before the purge job removes it for good (default 30).
- `jobDescriptions` — optional map of job name → human-readable description
  shown in the management page's Schedules & maintenance section (falls back
  to built-in descriptions when a job is missing).

## Features

- **Document store** — filesystem-backed, shard-organized by document ID,
  browsable without the app; `meta.json` sidecars (title, tags, status,
  timestamps, lock state).
- **Editing** — TOAST UI Editor (vendored), temporary-version auto-save with a 1.5s debounce,
  checkout-gated commits with a required comment, tags, history restore,
  delete. Checkouts are required before editing; everything else is read-only.
- **Deleted documents** — deleting a document (checkout-gated) moves it into
  the `__DELETED__` folder under the library root — never a permanent
  removal. Non-admins cannot see or open trashed documents (direct URL
  access returns 404). Admins get a `Show deleted` toggle in the document
  list: the list, search/tag filters and tag cloud then cover the trash
  folder only, and "Recently worked on" is unaffected. Opening a deleted
  document shows a `Restore document` action (re-homes the folder in the
  library) and a `Permanently delete` action that requires a 3-second
  cooldown before it can confirm. A scheduled `deletedPurge` job removes
  trashed documents older than `deletedDocumentsRetentionDays` (deletion
  time recorded in the document's metadata).
- **Version history** — timestamped snapshots on commit; browsable/restorable
  (restore creates a new version; history is never overwritten).
- **Images** — multipart upload via the editor with a required description
  (alt text), referenced by relative path; pruned by the link-cleanup job.
- **Tags & search** — tag filtering (multi-tag, wildcard), status/author/
  date filters, token-presence text search over title/description/first
  paragraph/image descriptions; recent-documents widget on the homepage. Tag
  editing supports suggestions from existing + system tags (`tags.txt`),
  multi-tag entry (space or a suggestion locks one in, Add/Enter commits the
  whole set), system tags (available for selection, never required) and
  mandatory tags (`mandatoryTags` config; commits and tag updates are rejected
  until every mandatory tag is present).
- **Descriptions** — each document has a plain-text description (a brief
  synopsis). It is entered on the creation form (multi-line, optional), frozen
  in the document's metadata, and updatable from the document sidebar once
  checked out. It is shown on the homepage list card and in the recent-documents
  hover preview. When the document was created from a template that has a
  **prefix** (stored in the template's sidecar `<name>.md.meta.json`), the
  full display form is `<prefix>: <description>` — the prefix is read-only and
  never editable.
- **Homepage pagination** — the homepage list shows a selectable page size
  (10/25/50/100, default 10, persisted per browser) with Prev/Next page
  controls; tag filtering and searching apply before pagination.
- **Template colours** — templates can carry a pastel colour in their sidecar
  metadata (`<name>.md.meta.json`, `{"color": "#f8c8dc"}`), chosen from a
  pastel palette when the template is created on the management page. The
  document records the template it was created from (`templateId`); the
  homepage resolves the template's colour and applies it to the
  recently-worked-on avatars and as a thick left border on the document list
  cards. Documents without a coloured template fall back to the default
  styling.
- **Supplementary files** — drag-and-drop or the sidebar "Add file" button
  attaches extra files to a document (stored in `supplementary/` under a
  sanitized form of the original filename, with a numeric suffix on
  collision). Each file gets a markdown link appended at the bottom of the
  document (the editor scrolls to it); unreferenced files — files not
  referenced by any markdown version (current or historical) — are pruned
  by the cleanup job. Markdown/HTML exports can include the `supplementary/`
  folder in the zip ("Include supplementary files in the zip" checkbox).
  The per-file cap is configurable via `maxSupplementaryMiB`.
- **Export** — Markdown (plain `.md`, or a zip with the `images/` folder when
  images exist), HTML (same zip behaviour), and PDF via the rayomd CLI
  (`utilities/rayomd`) with the option hidden when the executable is missing.
- **Templates** — markdown templates in `templates/`; the creation form has a
  Template dropdown (Blank + each template, configured default). A template
  may carry a display prefix and a pastel colour via a sidecar
  `<name>.md.meta.json` (`{"prefix": "System Process", "color": "#f8c8dc"}`);
  documents created from it freeze the prefix into their metadata (and record
  the template ID for colour lookups) and show `prefix: description` wherever
  the description appears. The management page's **+ New Template** flow has
  Name (with a live-derived, non-editable ID/slug label), Prefix and a pastel
  colour picker; all values are written to the sidecar file. The friendly
  name is what the New Document template dropdown shows (falling back to the
  file-based label for templates without one), and each template card has a
  delete button (removes the template file + sidecar; documents created from
  the template are kept). The
  management page lists the templates as thumbnails (same style as the
  homepage "Recently worked on" section); clicking one pops the shared Toast
  editor into the page with Save/Cancel buttons. Template editing uses the
  same editor as documents (WYSIWYG), but images and supplementary files are
  not supported.
- **Scheduled jobs & management** — scanner, lock reaper, temp sweeper,
  link cleanup (also cleans unreferenced supplementary files; both checks
  consider every markdown version, current + historical), reconciler,
  log purging, document importer, deleted-document purge.
  Every job run is recorded in the `system*.log` file (`scheduled` or
  `manual`). Admin management page — each job row shows the friendly name,
  the details line (interval, last run, runs, duration), the status pill and
  a manual invocation button on one wrapping line, with the description and
  an editable "Edit interval" section (seconds in, human-readable label under
  the input, saved live through the config endpoint) below it. The Templates
  section beside it lists the templates as hover-preview thumbnails (click to
  edit in place) with a **+ New Template** button that opens the editor to
  create a new template file. Editing an existing template also exposes its
  friendly name, prefix and colour; saving replaces the sidecar metadata
  (clearing a field removes it). Sections are separated by a horizontal rule. The separate Configuration form exposes the
  live-applicable keys — including
  `maxVersionsPerDocument`, `systemTagsFile`, `mandatoryTags`,
  `templateDirectory`, `defaultTemplate` (as a drop-down of the templates in
  the active templates folder), `rayomdPath`, `maxSupplementaryMiB`,
  `deletedDocumentsRetentionDays` and `jobDescriptions` — while keys that
  require a restart are deliberately not editable.
- **Locking** — multi-user checkout with TTL, confirm-timeout, persisted
  across restart (startup reconciliation), admin force-unlock.
- **Dev-mode user switcher** — header `<select>` over configured dev accounts
  with role chip; injected via `X-Dev-User`, dev mode only.

## API authorisation

Every `/api/*` endpoint requires an authenticated identity (dev-mode
`X-Dev-User` header or IIS claims) except `/api/health` and
`/api/auth/accounts`; unauthenticated API calls get **401**. Role gates:

- **viewer** — read-only (list/get/search/history/downloads).
- **editor** — create, edit, commit, temp scratch, uploads, restore a
  version, delete to trash. Content mutations additionally require the
  editor to hold the document checkout (otherwise 409).
- **admin** — everything above plus restore from trash, permanent delete,
  force-unlock, and the whole `/api/management/*` surface.

### Commit contract

`PUT /api/documents/{id}` is a version commit: it requires both `content`
and a non-empty `comment` (422 otherwise), and validates them **before**
writing anything — a rejected commit never changes `current.md` or history.
Metadata-only edits go through `PATCH /api/documents/{id}` (no comment
needed, no version snapshot). The temp-scratch endpoint rejects malformed
JSON with 400 rather than treating it as empty content.

Commits also support optimistic concurrency: send `baseUpdatedAt` (the
`updatedAt` your session checked out from) and the server rejects with
**409** when someone committed in between, so stale scratch can never
clobber a newer version. The frontend sends it automatically and offers
keep-or-discard choices on conflict. Deleting a document also purges its
scratch version first — a restored document never regains an orphaned
scratch.

## Tests

```sh
go test ./...
```

Unit + API integration tests (temp lifecycle, locks, exports, templates,
jobs, management endpoints, and more).

## Current caveats

- Lock-confirmation flow (`/lock/confirm`, polling-based notification) is
  specified but not yet wired in the UI.
- Editor is not keyboard-optimized (arrow-key navigation within the toolbar is
  not custom). Basic Tab/focus order works.
- Dev-mode user switcher is a dev-mode convenience, not a real auth boundary;
  never enable dev mode in IIS.
- Export is forced-attachment (download, not inline display).
