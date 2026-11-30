# Mark It Down — Deployment Guide

## Prerequisites

- Go 1.27+ (build machine only)
- A writable library folder (e.g. `E:\Library`)
- A Windows host (or any Linux/macOS host in dev mode)

## Build

```sh
go build -o markitdown.exe ./cmd/server
```

No web assets are embedded into the binary. The `web/` directory must be
deployed alongside the binary.

## Install

```
mark-it-down/
├── markitdown.exe
├── config.json
├── web/
└── data/            # created at runtime (cache.db, logs/)
```

## Configure `config.json`

See `conf/config.example.json` for the full schema. Key fields:

| Field | Meaning |
|---|---|
| `libraryFolder` | Document store — separate from the install root |
| `authMode` | `iis` (production) or `dev` (local only) |
| `listenAddr` | `127.0.0.1:8080` in dev; set to the IIS-facing address in prod |
| `expectedGroups` | Production group → role mapping (documentation/validation) |
| `devTestAccounts` | Dev-mode test accounts (never used in production) |
| `lockTTLSeconds`, `lockConfirmTimeoutSeconds` | Lock lifecycle |
| `maxVersionsPerDocument` | History retention |
| `tempFileMaxAgeSeconds` | Abandoned temp-file threshold |
| `jobIntervalsSeconds` | Per-job intervals (`cacheRebuilder` 0 = disabled) |

In dev mode the server refuses to bind to a non-localhost address.

## Run (development)

```sh
./markitdown -config conf/config.json
```

Then open <http://127.0.0.1:8080>. Use `conf/config.json` (gitignored) with
`authMode: "dev"` and the three dev test accounts.

## Run (production)

1. Install the binary, `config.json`, and `web/` under the install root.
2. Configure IIS as a reverse proxy to the app; wire up HTTPS + Windows
   Authentication + group claims (**(OPEN)** exact claim header mapping is
   deployment-specific).
3. Grant the service account read/write access to the library folder.
4. Configure `authMode: "iis"` and `expectedGroups`.
5. Set up the app as a Windows service or scheduled task.

## Scheduled jobs

In-process, interval-driven, never fatal:

- `scanner` — walks the library, prunes empty shards, invalidates cache
- `reconciler` — detects external metadata changes
- `lockReaper` — releases expired locks
- `tempSweeper` — prunes abandoned temp files past threshold
- `imageCleanup` — deletes unreferenced images + sidecars
- `cacheRebuilder` — full rebuild from filesystem (disabled by default)

## Front-end changes

Edit files under `web/` in place — no rebuild required. Restart the service
or wait for the web server to pick up changes (hot reload is **not**
guaranteed).

## Troubleshooting

| Symptom | Likely cause |
|---|---|
| `config error: libraryFolder: not accessible` | Path missing or not writable |
| `dev mode refuses to bind` | Dev mode on a non-localhost address; use 127.0.0.1 |
| 404 on documents | Library folder empty or path wrong |
| Versions not appearing | Commit requires a change comment |
| Images not showing | Uploaded but body references `images/<id>.<ext>` not the bare ID |
