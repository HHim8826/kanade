**English** | [繁體中文](README.zh-TW.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/cover-dark.webp">
  <img src="docs/images/cover.webp" width="960" alt="Kanade: a private, self-hosted music library. Download, tidy, keep it in your own cloud, play it anywhere.">
</picture>

# Kanade（奏）

A private, self-hosted music library: find releases through BitTorrent, choose the files, download, tidy, store them in your own Google Drive (or a folder or NAS on the server, a Cloudflare R2 bucket, a OneDrive), and play them from a browser on a computer or a phone (an Android app comes later). The interface speaks English, 日本語, 繁體中文 and 简体中文.

![Home: continue listening, recently played, unfinished dramas](docs/images/home.webp)

## What it does

- **Get music**: magnet links, `.torrent` files and RSS feeds (with rules and automatic downloads) through aria2, and direct HTTP/HTTPS links to an audio file or a zip. Links from feeds and pasted links never reach the server itself or its local network (a NAS there can be allowed in the download settings). You choose a torrent's files; a download larger than the server's staging space goes in batches, each imported and cleared before the next. Seeding stops by ratio or time.
- **Import and tidy**: reads tags (and guesses their text encoding), splits disc images by CUE sheet and converts other lossless formats to FLAC (FFmpeg), keeps CUE and log files with the album, and the scans that came with it (cover, booklet, disc, obi, TIFF and BMP included) as a gallery on the album's page, treats a folder as an album where the tags do not say. It can turn a whole download into one album with a section for each folder. It also offers MusicBrainz lookups, details read from a pasted VGMdb page, editing one album or many at once, categories, links to the works albums belong to (anime, games, books, as [Bangumi](https://bgm.tv) describes them, with each song's part: opening, ending, insert song…; albums chosen together link at once), an album's own Bangumi entry with your Bangumi collection of it (status, rating, tags, comment) managed from the album once you link your Bangumi account, and a history where every change can be undone. Each song keeps its artist, composer, lyricist and arranger as tagged; a name that is several artists ("A & B", "Character (CV: Voice actor)") is divided once you confirm how, after which each has a page of their own, a character linked with its voice actor. One artist written two ways (romaji on some songs, Japanese on others) can be merged into one, the other name kept as an alias: names that read alike (kana and romaji, either name order, case and width) are proposed, and the tags stay as they are. The **To organize** page gathers what needs a look: names to divide or merge, songs without an album or artist, missing files, failed imports.
- **Store**: every file goes to your own Google Drive and is checked by SHA-256 after upload; files dropped into a Drive inbox folder are imported by themselves. New imports can go instead to a folder on the server (a NAS mounted there), a Cloudflare R2 or other S3-compatible bucket, or a OneDrive; and a collection already in a folder, a bucket or a OneDrive can be imported where it is, read-only, with new files picked up by themselves. Each file is checked against what the storage says of it, but the SHA-256 is always Kanade's own. The server keeps only a playback cache, so a small VPS is enough.
- **Play**: queue, shuffle, repeat, shuffling the whole library or carrying on with it (instrumentals, karaoke and TV-size versions left out unless you want them, or only songs with a singing voice, which the server can tell by itself, telling a drama or a talk that was not marked as one from a song), gapless playback (a live album or a suite goes on without a break between songs), resuming dramas where they stopped, synced lyrics (from the files, LRC, or found on LRCLIB), finding a song by a line of its lyrics, bookmarks, a sleep timer, lock-screen controls, a low-data mode (songs streamed as Opus at 128 kbit/s, about a sixth of a FLAC, starting about a second after you press play while they are encoded), your devices (continue on your phone what your computer plays, with its queue and place, or use one device as the remote of another), and what you play shown as your Discord status ("Listening to Kanade"), set by the server once you link your Discord account, with nothing to install on your computer or phone.
- **Collect**: favorites, playlists, smart playlists that pick by rules (category, artist, composer, plays, last played, sung or instrumental…). They are on the **My music** page, with your bookmarks, play history, listening statistics (with a picture of your year to keep or share) and Bangumi collections; the library holds the music itself.
- **Find**: search puts the best match first and groups songs, artists, albums and works, opens from any page with `/` or Ctrl+K, and keeps your recent searches; the library's albums, songs and artists can be sorted and filtered in place.
- **My listening**: time actually heard per day as a year's heat map, rankings and trends for any period, export as CSV or JSON.
- **Your site**: sign in with a password or a passkey; pick one of three interface styles (classic, Material 3 Expressive, or Neural Expressive, whose light takes the colours of the cover playing), three colour schemes, light, dark or following the system, and the language; give the site your own name and icon (the tab, the installed app, the login page and the Discord status follow), and let the tab's title show the song playing and where it is. A single Go binary sized for a 1.5 GB VPS.

| | |
|---|---|
| ![An album: quality, categories, its work and Bangumi collection](docs/images/album.webp) | ![Now playing, with synced lyrics (dark theme)](docs/images/now-playing.webp) |
| ![My listening: heat map and periods](docs/images/stats.webp) | ![A smart playlist and its preview](docs/images/smart-playlist.webp) |
| ![Tasks: downloads, seeding and imports](docs/images/tasks.webp) | ![Choosing the files of a download](docs/images/downloads.webp) |

![On a phone: home, now playing, an album (rose dark theme)](docs/images/phone.webp)

The screenshots use a made-up demo library: the albums, artists, lyrics, covers and works were invented for it. They show the interface in Traditional Chinese.

## Install

On a Linux server (amd64 or arm64), as root:

```bash
curl -fsSL https://github.com/HHim8826/kanade/releases/latest/download/kanade.sh -o kanade.sh && sudo bash kanade.sh
```

The script comes from the latest release, the same one it installs. To check it before running it, download that release's `SHA256SUMS` beside it and run `sha256sum -c --ignore-missing SHA256SUMS`.

Where GitHub is slow (mainland China), put a proxy in front of the address, for example `https://ghproxy.net/https://github.com/HHim8826/kanade/releases/latest/download/kanade.sh`; the script asks for the same proxy for its downloads.

What the script does:

- installs the release for the machine into `/opt/kanade` (data in `/opt/kanade/data`);
- runs it as a `kanade` system account under systemd, OpenRC or SysV init, and sets it to start at boot. Where there is none of these, as in a container, it runs in the background and starts at boot through cron `@reboot` when cron is there;
- installs aria2 and FFmpeg if you agree, from the system's packages. Where those have neither (RHEL and its relatives, Amazon Linux), it uses the static builds Kanade is developed with, in `/opt/kanade/tools`; FFmpeg's is a 150 MB download;
- creates an administrator with a random password and prints it.

Afterwards `sudo kanade-manager` opens the same menu:

| Command | |
|---|---|
| `kanade-manager install` / `update` / `uninstall` | Update checks the download against `SHA256SUMS`, stops the service and backs up the database, and goes back to the old version if the new one does not start; should the new one have upgraded the database already, that goes back to the backup too (the upgraded one stays in `data/backups/`). It also replaces `kanade-manager` itself with the release's script (checked the same way), even when Kanade is already up to date. Uninstall keeps the data unless you type `DELETE`, which removes only what Kanade itself made (database, settings, backups, caches, unfinished downloads): music folders inside the data directory are listed and stay, unless you then type `DELETE MUSIC`. |
| `kanade-manager status` / `start` / `stop` / `restart` / `log [-f]` | Status also says whether Kanade starts at boot. |
| `kanade-manager autostart [on\|off]` | Start at boot or not (systemd, OpenRC, SysV or cron, whichever the machine uses); without an argument it shows the setting and asks. |
| `kanade-manager password` | Reset a password (random or your own); every login of that account ends. |
| `kanade-manager config` | Change the public address, the listen address, and the proxy in front (Cloudflare, or Nginx or Caddy on the machine): only the proxy named there is believed about a client's address, which the login throttle goes by. |
| `kanade-manager backup` / `restore` | Backups go to `data/backups/`; a restore saves the current database first. The server also copies the database every day to Google Drive's `Kanade/backups`, or to the `backups` folder of a storage location you choose under **Settings → Music storage → Database backup**. The 14 latest are kept, counted from the copies in that folder (other files there are left alone), so a restored database does not lose track of the ones made after it; while the backups go to a storage location, it cannot be removed. To restore one, download it into `data/backups/` and run `restore`. Of the copies made before updates, the 5 latest are kept. |
| `kanade-manager tools` | Install aria2 and FFmpeg later, when they were skipped or the packages had none. |
| `kanade-manager language [zh-Hant\|zh-Hans\|en\|ja]` | The language of the script itself. A new installation starts in the system's language, or Traditional Chinese when it says none (a bare `C` locale); `--lang en` before or after any command speaks another one just this once. |

Without questions (for automation): `sudo env KANADE_YES=1 KANADE_PUBLIC_URL=https://music.example.com KANADE_TRUSTED_PROXY=cloudflare bash kanade.sh install`; the header of `scripts/kanade.sh` lists the other settings, such as `KANADE_INIT=systemd|openrc|sysv|none` and `KANADE_LANG=en`.

**Connecting Google Drive.** Kanade reaches Drive with your own OAuth client from Google Cloud; **Settings → Music storage** walks through creating it and shows the redirect URI to register. Google sends the browser back only to https domains (or localhost): behind a domain with https (Cloudflare Tunnel, Caddy, Nginx) it returns to Kanade by itself; reached by an IP address, Kanade registers `http://localhost/oauth/google/callback` and you paste the address the browser ends on. Passkeys need https in any case, and over plain http the password is sent unencrypted.

**Signing in.** Wrong passwords are limited to 5 in 15 minutes from one address (an IPv6 /64 counts as one) and to 30 from all addresses together. Reaching the second limit means someone is guessing: until it passes, a password logs in only from a browser that has logged in here before, while passkeys still work and a signed-in page can still change the password or add a passkey. The addresses come from the proxy set with `kanade-manager config`.

**Discord status.** In the [Discord Developer Portal](https://discord.com/developers/applications), create an application named Kanade (the status reads "Listening to Kanade"), turn on the Discord Social SDK for it (its Getting Started form; there is nothing to download), and under OAuth2 → Redirects add `https://<your address>/oauth/discord/callback`. Put its Client ID and Client Secret under **Settings → Linked accounts** and link your Discord account. While you play, the server sets your status: the song's title, and the artist, album, progress and album cover you choose to show. The cover is the picture of the album's Bangumi entry, or, if you choose, Kanade's own cover through a public address made for Discord. A pause is shown for 10 minutes at most, and Kanade is not connected to Discord while nothing plays. Discord documents this presence permission only for its Social SDK, so Discord may change how it works.

**Bangumi.** Create an application at [bgm.tv/dev/app](https://bgm.tv/dev/app) with the callback `https://<your address>/oauth/bangumi/callback`, put its App ID and App Secret under **Settings → Linked accounts**, and link your Bangumi account. Kanade changes your Bangumi collection only when you save in an album's collection dialog, or link an album's entry with “Add it to my Bangumi collection when linking” ticked; playing and browsing change nothing there.

Each service has its own callback address (`/oauth/google/…`, `/oauth/discord/…`, `/oauth/bangumi/…`, `/oauth/onedrive/…`); the settings page shows each one to copy.

**Language.** Each browser chooses its own, on the sign-in page or under **Settings → Appearance → Language** (设置 → 外观, 設定 → 外観): English, 日本語, 繁體中文, 简体中文, or the browser's. A browser that never chose shows Traditional Chinese. Changing it does not reload the page or stop the music, and what you were typing stays. Not translated: your library itself (titles, artists, playlists, folder names such as `inbox/重複`), entries of the edit history from before v0.4.0, and technical messages passed on from aria2, FFmpeg or a cloud service. A text that is missing in a language shows in Traditional Chinese.

**Storage locations.** Under **Settings → Music storage → Storage locations**, add a place either to keep new imports in (a managed location, chosen as where new imports go) or to import a collection from where it is (a read-only source: Kanade never writes, moves or deletes anything there, and deleting a song in Kanade leaves its file). Kanade talks to each service itself; there is nothing else to install.

- *A folder or a NAS.* Give the path on the server. The `kanade` account must be able to write there (managed: `sudo chown -R kanade: /mnt/nas/kanade`, or the mount's `uid=` option for SMB/NFS) or read there (a source). The systemd unit only makes `/usr`, `/boot` and `/etc` read-only, so `/mnt`, `/srv` and `/media` are fine. A managed folder holds a `.kanade-store` file: while the NAS is not mounted, nothing is written to the disk beneath it, and a source that suddenly looks empty is taken for unmounted rather than emptied. To have Kanade wait for the mount at boot, `sudo systemctl edit kanade` and add `[Unit]` `RequiresMountsFor=/mnt/nas`.
- *Cloudflare R2 (or another S3-compatible service).* In Cloudflare, R2 → Manage API tokens, create a token with Object Read & Write (managed) or Object Read only (a source), limited to the bucket; give Kanade its Access Key ID, Secret Access Key, the bucket's S3 API endpoint (`https://<account ID>.r2.cloudflarestorage.com`), the bucket and a folder in it. The bucket stays private: the server signs its reads, and plays with ranged reads. Large files are uploaded in parts that resume after an interruption; deleted files go to `.kanade-trash/` in the bucket for 30 days. The keys can be replaced later (**Update key**); new ones are tried before they are kept.
- *OneDrive.* As with Drive, Kanade uses an app you register yourself, so your sign-in never passes through anyone else's server. In [Microsoft Entra → App registrations](https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade), make a new registration for personal and work accounts, with a Web redirect URI of `https://<your address>/oauth/onedrive/callback` (the settings page shows it; reached by an IP address, Kanade uses `http://localhost/oauth/onedrive/callback` and you paste the address the browser ends on); then add a client secret under Certificates & secrets and copy its value. Kanade asks for `Files.Read` (a source) or `Files.ReadWrite` (managed) when you sign in; no API permission needs adding and no administrator consent. Then choose the folder. China's OneDrive (21Vianet) and the US government cloud are supported too. A source's songs are fetched one by one when imported, checked against OneDrive's quickXorHash, and streamed from OneDrive when played. Client secrets expire after 24 months at most: replace them with **Update client secret**.

A source can name a category: the albums imported from it from then on are put in it. Once there are storage locations, the library's albums can be filtered by where their files are (all, Google Drive, or a location), and selecting them all sorts out the albums already imported at once.

To change places, move the files: **Move to…** on a managed location's row (or Google Drive's) moves every library file there to another location, and **Move files** in an album's menu or on a selection of albums moves just those albums. Each file is copied and checked against its SHA-256 before the library reads it from the new place; the old copy goes to its location's trash 15 minutes later. The task page follows the move, and a destination that is offline or full is tried again by itself. A source's files are never moved. A managed location cannot be removed while the library has files there (move them first), nor while a move is bringing files into it, nor while the database's backups go there.

## Layout

| Path | What it is |
|---|---|
| `server/` | The Go service (`kanade`): API, importer, storage (Drive, folders, S3/R2, OneDrive), aria2 downloads, streaming cache, listening statistics, embedded web client |
| `server/internal/web/static/` | Browser client (Preact + htm, no build step), served at `/app/` |
| `server/scripts/upload-folder.py` | Command-line uploader, and the reference for how clients upload |
| `server/scripts/webtest/` | The browser test: builds a demo library with FFmpeg, starts Kanade and checks its pages in Chrome (accessibility with axe-core in light and dark, keyboard and focus, the main flows, and that nothing on a page moves after it shows) |
| `scripts/kanade.sh` | Install and manage script (`kanade-manager`) |
| `.github/workflows/ci.yml` | CI for pushes to main and pull requests: gofmt, vet, tests with the race detector (with aria2 and FFmpeg), the web client check (`server/scripts/check-web.mjs`), the web client in a browser, shellcheck and actionlint |
| `.github/workflows/release.yml` | Runs CI, then builds and publishes a release for each version tag |
| `docs/` | Decisions (D1–D17), the current backend design with the API, a changelog of what each version did and how it was checked; `docs/images/` holds the cover and the screenshots above |

## Build and run

Requires Go 1.27+. Pure Go (no cgo), so it cross-compiles for linux/amd64 and linux/arm64.

```bash
cd server
go test ./...
go build -o bin/kanade ./cmd/kanade

export KANADE_DATA=/path/to/data          # database, settings, staging, cache; created with mode 0700
./bin/kanade config set public_url https://music.example.com
./bin/kanade config set listen 127.0.0.1:8080
printf '%s\n' 'a long password' | ./bin/kanade user add admin
./bin/kanade serve
```

Settings live in the data directory's `config.json` (`kanade config` shows them); the flags of `serve` (`-listen`, `-public-url`, `-aria2`) override them for one run. Settings that the web page changes (cache and staging sizes, download limits, seeding, Drive sync) are kept in the database and take effect at once. `kanade backup FILE` copies the database while the service runs.

`serve` looks for `aria2c` next to the binary, at `$KANADE_ARIA2` (or the `aria2` setting), in `tools/aria2/` of the checkout the binary or the working directory is in, and on `PATH`; without it the server runs with downloads off. FFmpeg (`$KANADE_FFMPEG`, `tools/ffmpeg/bin/` beside the data directory, or `PATH`, with `ffprobe` next to it) converts lossless formats to FLAC and splits disc images by their CUE sheets; without it those files wait.

## Releases

Push a version tag and GitHub Actions runs CI, then builds and publishes the release the install script downloads (`kanade-linux-amd64.tar.gz`, `kanade-linux-arm64.tar.gz`, `kanade.sh`, `SHA256SUMS` covering those three, and `VERSION`):

```bash
git tag v0.1.0 && git push origin v0.1.0
```

A tag with a hyphen (`v0.2.0-rc1`) is published as a pre-release, which `latest` skips. Running the workflow by hand builds the same files as an artifact without releasing them. CI must pass on the tagged commit, gofmt included, or nothing is released.

## License

[AGPL-3.0](LICENSE). If you run a modified Kanade for other people, offer them its source. The bundled Preact and htm keep their own licenses (`server/internal/web/static/vendor/`).

Vocal detection, when you turn it on, downloads Essentia's YAMNet and its voice/instrumental classifier (© Music Technology Group, Universitat Pompeu Fabra; Creative Commons Attribution-NonCommercial, for non-commercial use only) from [essentia.upf.edu](https://essentia.upf.edu/models.html) and checks their SHA-256. They are not part of Kanade; Kanade runs them in plain Go, with nothing else to install.

## Design notes

Start with `docs/decisions.md` and `docs/backend-design.md`. In short: Drive is accessed directly through its REST API (D1), and so are S3/R2 (signed by Kanade itself) and OneDrive (Microsoft Graph), without rclone; every file is verified by SHA-256 after upload; playback downloads the whole track into a local cache in the background, because each Drive request costs about 0.6 s (D7), and the first seconds of the songs you are likely to play next are read ahead; everything is sized for a 1.5 GB RAM VPS. Listening statistics count time actually heard, cut into 15-minute spans so any time zone's days add up.
