# Mark It Down

A reliable, human-inspectable markdown document store in the filesystem,
with a word-processing-style editor, version history, tags, and multi-user
safe locking.

See `../notes/technical-spec.md` for the full specification,
`../notes/development-plan.md` for the original build plan, and
`../notes/development-plan-v2.md` for the WYSIWYG editor plan.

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

## Status

- Go backend: library indexing, metadata sidecars, version history + restore,
  multipart image upload, metadata search, multi-user locking, TTL sweep,
  temp-file scratch lifecycle (`PUT/DELETE /api/documents/{id}/temp`,
  `GET .../temp/download`), frontend shell serving, per-route auth modes.
- Frontend (`web/`, no build step): two page-types —
  - **Homepage** (`index.html`): document selection with debounced
    filter/search (q/status/tag) — click through to the document page.
  - **Document page** (`document.html`): TOAST UI Editor v3.2.3 (vendored, no CDN)
    with a full toolbar, inline image-upload flow with a required description
    (no browser popups anywhere), sanitized preview, document creation (new
    mode), checkout-gated editing (scratch sync, commit with required comment,
    tags, status, history restore, delete), and a management sidebar
    (Checkout/Status/Tags/Details/History/Delete). Editing is only possible
    after a manual checkout; the rest is read-only.
  - Backend scratch-file sync (1.5s debounce) never leaks into history; a
    dedicated `PATCH` endpoint (`/api/documents/{id}`) handles metadata-only
    edits (title/status/tags) without writing version snapshots.
- Tests: `go test ./...` (unit + API integration, temp lifecycle covered).

## Current caveats

- Lock-confirmation flow (`/lock/confirm`, polling-based notification) is
  specified but not yet wired in the UI.
- The `imagesPreviewHandler` maps relative image paths to the API image route;
  drag-drop/paste upload works via the editor's upload flow.
- Editor is not keyboard-optimized (arrow-key navigation within the toolbar is
  not custom). Basic Tab/focus order works.
