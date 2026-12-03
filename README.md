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

- `libraryFolder`, `cacheDb`, `webRoot`, `listenAddr` — paths and bind address
  (relative paths resolve against the application root).
- `authMode` (`dev` | `iis`) — dev mode injects claims from `devTestAccounts`;
  IIS mode maps roles from `expectedGroups`.
- `jobIntervalsSeconds` — scanner/lock-reaper/temp-sweeper/image-cleanup/
  reconciler/cache-rebuilder/log-purging cadences (0 disables).
- `templateDirectory` / `defaultTemplate` — where markdown templates are
  stored (default `templates`) and which template is preselected when
  creating a new document (default: Blank).
- `rayomdPath` — rayomd executable used for PDF export (default
  `utilities/rayomd`). The PDF download option is hidden when it is not
  present/executable.
- `logLevel`, `logDirectory`, `logRetentionDays`, `importFolder`,
  `importScanIntervalSeconds`, `lockTTLSeconds`,
  `lockConfirmTimeoutSeconds`, `maxVersionsPerDocument`,
  `tempFileMaxAgeSeconds`, `tags`, `preApprovedTags`, `enableHotReload`.

## Features

- **Document store** — filesystem-backed, shard-organized by document ID,
  browsable without the app; `meta.json` sidecars (title, tags, status,
  timestamps, lock state).
- **Editing** — TOAST UI Editor (vendored), scratch-sync with a 1.5s debounce,
  checkout-gated commits with a required comment, tags, history restore,
  delete. Checkouts are required before editing; everything else is read-only.
- **Version history** — timestamped snapshots on commit; browsable/restorable
  (restore creates a new version; history is never overwritten).
- **Images** — multipart upload via the editor with a required description
  (alt text), referenced by relative path; pruned by the image-cleanup job.
- **Tags & search** — tag filtering (multi-tag, wildcard), status/author/
  date filters, token-presence text search over title/first paragraph/image
  descriptions; recent-documents widget on the homepage.
- **Export** — Markdown (plain `.md`, or a zip with the `images/` folder when
  images exist), HTML (same zip behaviour), and PDF via the rayomd CLI
  (`utilities/rayomd`) with the option hidden when the executable is missing.
- **Templates** — markdown templates in `templates/`; creation form has a
  Template dropdown (Blank + each template, configured default).
- **Scheduled jobs & management** — scanner, lock reaper, temp sweeper,
  image cleanup, reconciler, cache rebuilder, log purging, document importer;
  admin management page with live intervals (human-readable), manual
  invocation and live config editing (no restart).
- **Locking** — multi-user checkout with TTL, confirm-timeout, persisted
  across restart (startup reconciliation), admin force-unlock.
- **Dev-mode user switcher** — header `<select>` over configured dev accounts
  with role chip; injected via `X-Dev-User`, dev mode only.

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
