# Mark It Down — Feature Guide

## Editing

- Word-processing-style editing; WYSIWYG editor (plain JS, `web/`).
- On edit, a scratch file is created in `temp/` (never part of version history).
- On commit, `current.md` is written from the scratch file; a timestamped
  snapshot + record is written to `history/`; the comment is required.
- Older versions are browsable and restorable (restore creates a new version;
  history is never overwritten).

## Metadata

`meta.json` sidecar — title, slug, tags, status (draft/published), timestamps,
creator/updater, lock state. Editable by humans; external edits are detected by
the reconciler job. Tags are open-policy by default or pre-approved via config.

## Locking

- First editor to acquire a lock gets write rights; others see read-only.
- Explicit release via UI, or automatic release after TTL/confirm-timeout.
- Persisted across restart; startup reconciliation validates timestamps.
- Force unlock by admins — temp file is NOT deleted; the user is informed and
  offered a download of their in-progress version.
- Known limitation: the temp-file comparison uses file-creation timestamps and
  can be misleading after external edits or restores (spec §15).

## Images

- Uploaded via the editor into `images/` with a required description (alt text).
- Referenced by relative path in the body (`images/<id>.<ext>`).
- Files no longer referenced by links are pruned by the link-cleanup job (with sidecar).

## Search

- Metadata filters: tags, status, author, date range.
- Text: token-presence / prefix matching over title, first paragraph, and
  image descriptions (not full-body indexing).

## Storage

Documents live in `<shard>/<document-id>/` under the library root (e.g.
`on/onboarding-guide/`). The shard is the first two characters of the ID.
Everything stays relative to the document folder, so the library is browsable
in File Explorer when the app is unavailable.

## Open items (not implemented)

- IIS exact claim-header mapping
- Dev-mode non-production detection mechanism
- App-side session/CSRF protection beyond the Origin check
- Unlock-notification mechanism (WebSocket vs. polling)
- Additional document workflow states
- Web-root hot reload
