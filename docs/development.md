**English** | [繁體中文](development.zh-TW.md)

# Developing Kanade

- [Layout](#layout)
- [Build and run](#build-and-run)
- [Tests](#tests)
- [Releases](#releases)
- [Design in short](#design-in-short)

## Layout

| Path | What it is |
|---|---|
| `server/` | The Go service (`kanade`): API, importer, storage (Drive, folders, S3 and R2, OneDrive), aria2 downloads, streaming cache, listening statistics, and the web client embedded in it |
| `server/internal/web/static/` | The web client (Preact and htm, no build step), served at `/app/` |
| `server/internal/web/static/locales/` | Its translations. The Traditional Chinese text in the code is the key ([D17](decisions.md)) |
| `server/internal/reason/` | The errors a client says in its own language, by code |
| `server/scripts/check-web.mjs` | Checks the client's syntax, imports and translations |
| `server/scripts/webtest/` | The browser test |
| `server/scripts/upload-folder.py` | Uploads a folder from the command line; the reference for how clients upload |
| `scripts/kanade.sh` | The install and manage script (`kanade-manager`) |
| `.github/workflows/` | `ci.yml` for pushes and pull requests, `release.yml` for version tags |
| `docs/` | This page, the [user guide](guide.md), and in Traditional Chinese the [decisions](decisions.md), the [backend design with the API](backend-design.md) and the [changelog](changelog.md) |

## Build and run

You need Go 1.27 or later. It is pure Go (no cgo), so it cross-compiles for linux/amd64 and linux/arm64.

```bash
cd server
go build -o bin/kanade ./cmd/kanade

export KANADE_DATA=/path/to/data          # database, settings, staging, cache; made with mode 0700
./bin/kanade config set public_url https://music.example.com
./bin/kanade config set listen 127.0.0.1:8080
printf '%s\n' 'a long password' | ./bin/kanade user add admin
./bin/kanade serve
```

**Settings** are in the data directory's `config.json`; `kanade config` shows them. The flags of `serve` (`-listen`, `-public-url`, `-aria2`) override them for one run. What the web page changes (cache and staging sizes, download limits, seeding, Drive sync) is in the database and takes effect at once.

**The database** can be copied while the server runs, with `kanade backup FILE`.

**aria2** is looked for next to the binary, at `$KANADE_ARIA2` or the `aria2` setting, in `tools/aria2/` of the checkout, and on `PATH`. Without it, downloads are off.

**FFmpeg** is looked for at `$KANADE_FFMPEG`, in `tools/ffmpeg/bin/` beside the data directory, and on `PATH`, with `ffprobe` next to it. Without it, files to be converted or split wait, and data saver, volume balance and vocal detection are off.

## Tests

```bash
cd server
go vet ./... && go test ./...
node scripts/check-web.mjs
cd scripts/webtest && npm ci && node run.mjs [part]
```

The browser test builds a demo library with FFmpeg, starts Kanade and checks its pages in Chrome: accessibility with axe-core in light and dark, keyboard and focus, the main flows, all four languages, and that nothing on a page moves after it shows. Without a part named, all of them run side by side.

CI runs all of this on pushes to main and on pull requests, the Go tests with the race detector, and also gofmt, shellcheck, actionlint and the tests of the install script.

## Releases

Push a version tag. GitHub Actions runs CI, then builds and publishes what the install script downloads: `kanade-linux-amd64.tar.gz`, `kanade-linux-arm64.tar.gz`, `kanade.sh`, `SHA256SUMS` of those three, and `VERSION`.

```bash
git tag v1.2.3 && git push origin v1.2.3
```

- A tag with a hyphen (`v1.2.3-rc1`) becomes a pre-release, which `latest` skips.
- Running the workflow by hand builds the same files as an artifact and releases nothing.
- If CI does not pass on the tagged commit, nothing is released.

## Design in short

- Google Drive is reached through its REST API (D1), OneDrive through Microsoft Graph, and S3 and R2 with requests Kanade signs itself. There is no rclone.
- Every file is checked by SHA-256 after it is uploaded.
- Each request to Drive costs about 0.6 s. So a song played is fetched whole into a local cache in the background (D7), and the first seconds of the songs you are likely to play next are read ahead.
- Listening statistics count the time really heard, in spans of 15 minutes, so that the days of any time zone add up.
- Everything is sized for a VPS with 1.5 GB of memory.

Start with the [decisions](decisions.md) and the [backend design](backend-design.md), both in Traditional Chinese.
