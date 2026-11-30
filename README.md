# Mark It Down

A reliable, human-inspectable markdown document store in the filesystem,
with a word-processing-style editor, version history, tags, and multi-user
safe locking.

See `technical-spec.md` for the full specification, `development-plan.md` for the
original build plan, and `development-plan-v2.md` for the EasyMDE WYSIWYG plan.

## Build

```sh
go build -o markitdown ./cmd/server
```

## Run (development)

```sh
./markitdown -config conf/config.json
```

## Deploy (test build)

`deploy/` holds the isolated test build: its own binary, config, library
folder, database, and a synced `web/` copy. Built/synced via `deploy/sync-web.sh`
(or manually: sync `web/` → `deploy/web/`, `go build -o deploy/markitdown ./cmd/server`).
Run it from the `deploy/` directory:

```sh
cd deploy && ./markitdown -config conf/config.json
```

## Status

- Go backend: library indexing, metadata sidecars, version history + restore,
  multipart image upload, metadata search, multi-user locking, TTL sweep,
  temp-file scratch lifecycle (`PUT/DELETE /api/documents/{id}/temp`,
  `GET .../temp/download`), frontend shell serving, per-route auth modes.
- Frontend (`web/`, no build step): EasyMDE 2.21.0 (vendored, no CDN) with a
  toolbar (bold/italic/strike/headings, lists, quote, code, links, upload-image,
  table, hr, preview, side-by-side, fullscreen), inline image-upload flow with
  a required description (no browser popups anywhere), sanitized read-only
  preview (DOMPurify-style whitelist, scripts/forms/iframes/event handlers
  stripped), document list + detail view, commit flow with required comment,
  version history panel, lock acquire/release, two-step inline delete, and
  backend scratch-file sync (1.5s debounce) that never leaks into history.
- Tests: `go test ./...` (unit + API integration, temp lifecycle covered).

## Current caveats

- Lock-confirmation flow (`/lock/confirm`, polling-based notification) is
  specified but not yet wired in the UI.
- The `imagesPreviewHandler` maps relative image paths to the API image route;
  drag-drop/paste upload works via EasyMDE's upload button/flow.
- Editor is not keyboard-optimized (arrow-key navigation within the toolbar is
  not custom). Basic Tab/focus order works.
