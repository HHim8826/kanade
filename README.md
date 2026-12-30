**English** | [繁體中文](README.zh-TW.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/cover-dark.webp">
  <img src="docs/images/cover.webp" width="960" alt="Kanade: a private, self-hosted music library. Download, tidy, keep it in your own cloud, play it anywhere.">
</picture>

# Kanade（奏）

[![Latest release](https://img.shields.io/github/v/release/HHim8826/kanade)](https://github.com/HHim8826/kanade/releases/latest)
[![CI](https://github.com/HHim8826/kanade/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/HHim8826/kanade/actions/workflows/ci.yml)

A private, self-hosted music library. Kanade downloads releases, tidies them into albums, keeps the files in storage of your own, and plays them in the browser of your computer or phone.

- **Your own storage**: Google Drive, OneDrive, Cloudflare R2 or another S3 service, or a folder or NAS on the server. The server itself keeps only a playback cache.
- **Small**: a single Go binary, made for a VPS with 1.5 GB of memory.
- **Four languages**: English, 日本語, 繁體中文 and 简体中文.

**[Features](#features)** · **[Screenshots](#screenshots)** · **[Install](#install)** · **[User guide](docs/guide.md)** · **[Development](docs/development.md)**

![Home in Material 3 Expressive: the song playing and recently played](docs/images/en/home.webp)

Kanade is made for one person: any further account sees the same library, favorites and history. An Android app is planned; for now, add the web page to your phone's home screen and it opens like one.

## Features

### Get music

- **Download** magnet links, `.torrent` files and RSS feeds, with rules for automatic downloads. You choose the files; a download too large for the server goes in batches.
- **Upload** files, folders and zips from the browser, or give a direct link to an audio file or a zip.
- **Drop** files into the `Kanade/inbox` folder of your Google Drive, and they are imported by themselves.
- **Keep what you have where it is**: a collection in a folder, a bucket or a OneDrive is imported in place, read-only, and new files there are picked up.

### Tidy it

- Tags are read, and their text encoding worked out. Disc images are split by their CUE sheet, and other lossless formats become FLAC.
- Booklet scans, CUE sheets and logs stay with their album; the scans are a gallery on its page.
- Details come from MusicBrainz or a pasted VGMdb page. Edit one album or many at once, and sort them into categories.
- A credit such as "A & B" or "Character (CV: Voice actor)" is divided into its artists, and an artist written two ways is merged into one, once you confirm it.
- Albums link to the anime, game or book they belong to, as [Bangumi](https://bgm.tv) describes it, with each song's part: opening, ending, insert song.
- **To organize** gathers what needs a look. Every edit is in the history and can be undone.

### Play it

- Queue, shuffle and repeat, gapless playback, bookmarks, a sleep timer, lock-screen controls and keyboard shortcuts.
- Synced lyrics from the file, an LRC or [LRCLIB](https://lrclib.net), and a search that finds a song by a line of them.
- A ten-band equalizer, and volume balance by song or by album.
- Shuffling the whole library leaves out instrumentals and short versions, or plays only songs with vocals, which the server can tell by itself.
- **Data saver** streams Opus at 128 kbit/s, about a sixth of a FLAC.
- **Devices**: carry on here with the queue another device plays, or use one device as the remote of another.
- Audio dramas go on from where you stopped.

### Collect and look back

- Favorites, playlists, and smart playlists that pick songs by rules.
- Listening statistics from the time really heard: a heat map of the year, rankings and trends for any period, a picture of your year, and export as CSV or JSON.
- Once linked, what you play shows as your Discord status, and you keep your Bangumi collection from the album pages.

### Make it yours

- Three styles (Classic, Material 3 Expressive, Neural Expressive), three color schemes, light and dark. The two Expressive styles can take their colors from the cover playing.
- Your own name and icon for the site.
- Sign in with a password or a passkey.

### Formats

| | Formats |
|---|---|
| Kept as they are | FLAC, MP3, AAC (M4A), Ogg Vorbis, Opus |
| Turned into FLAC, without loss | WAV, AIFF, APE, TAK, WavPack, TTA, ALAC |
| Not supported | DSD, WMA and other lossy formats |

## Screenshots

<table>
<tr>
<td width="50%" valign="top"><img src="docs/images/en/album.webp" alt="An album in Neural Expressive, dark: quality, category, its work and Bangumi collection"><br>An album, with its work and Bangumi collection</td>
<td width="50%" valign="top"><img src="docs/images/en/now-playing.webp" alt="Now playing in Neural Expressive, dark, with synced lyrics and lights in the colors of the cover"><br>Now playing, with synced lyrics and the colors of the cover</td>
</tr>
<tr>
<td width="50%" valign="top"><img src="docs/images/en/stats.webp" alt="Listening statistics in Material 3 Expressive: a heat map of the year"><br>A year of listening</td>
<td width="50%" valign="top"><img src="docs/images/en/year-card.webp" alt="The picture of a year: hours, months, and the albums, artists and songs heard most"><br>The year as a picture to share</td>
</tr>
<tr>
<td width="50%" valign="top"><img src="docs/images/en/search.webp" alt="Searching for a word: the best match, songs, albums and lines of lyrics"><br>Search, which looks in the lyrics too</td>
<td width="50%" valign="top"><img src="docs/images/en/smart-playlist.webp" alt="A smart playlist: its rules and the songs they pick"><br>A smart playlist and what it picks</td>
</tr>
<tr>
<td width="50%" valign="top"><img src="docs/images/en/equalizer.webp" alt="Volume balance and the ten-band equalizer in Material 3 Expressive, dark"><br>Volume balance and the equalizer</td>
<td width="50%" valign="top"><img src="docs/images/en/tasks.webp" alt="Tasks: downloads, seeding and imports"><br>Downloads and imports</td>
</tr>
</table>

![On a phone: home in Material 3 Expressive, now playing in Neural Expressive (dark), an album in Classic](docs/images/en/phone.webp)

On a phone, in the three styles: Material 3 Expressive, Neural Expressive and Classic.

The library in the pictures is made up: its albums, artists, lyrics, covers and works were invented for them.

## Install

You need a Linux server (amd64 or arm64) and root. A domain with https is best: passkeys need it, and Google Drive connects more simply with it. An IP address works too.

```bash
curl -fsSL https://github.com/HHim8826/kanade/releases/latest/download/kanade.sh -o kanade.sh
sudo bash kanade.sh
```

The script installs Kanade in `/opt/kanade`, starts it at boot, and offers to install aria2 (for BitTorrent) and FFmpeg (for converting). At the end it shows the address and the administrator's password. The guide has [how to check the script first, install without questions, or use a GitHub mirror](docs/guide.md#installing).

**Then:**

1. Open the address and sign in.
2. Under **Settings → Music storage**, connect [Google Drive](docs/guide.md#google-drive) or add [another place](docs/guide.md#where-the-music-is-kept) for your music.
3. Under **Tasks**, add a download, upload music or subscribe to a feed.

**Later**, `sudo kanade-manager` opens a menu; each entry is a command too:

| Command | What it does |
|---|---|
| `kanade-manager update` | Updates Kanade and the script. The database is backed up first, and the old version comes back if the new one does not start. |
| `kanade-manager backup` / `restore` | Backs up the database, or restores a copy. |
| `kanade-manager password` | Resets a password. |
| `kanade-manager config` | Changes the address, the port, or the proxy in front. |
| `kanade-manager status` / `log` | Shows whether it runs, and its log. |
| `kanade-manager uninstall` | Removes Kanade. Your data stays unless you say otherwise. |

[All commands](docs/guide.md#kanade-manager)

## Documentation

| Document | What is in it |
|---|---|
| [User guide](docs/guide.md) | Connecting storage, Discord and Bangumi; moving files; backups; `kanade-manager` |
| [Development](docs/development.md) | Layout of the code, building, tests, releases |
| [Decisions](docs/decisions.md) · [Backend and API](docs/backend-design.md) · [Changelog](docs/changelog.md) | Why things are as they are, how the server works, and what each version changed (in Traditional Chinese) |

## License

[AGPL-3.0](LICENSE). If you run a modified Kanade for other people, offer them its source. The bundled Preact and htm keep their own licenses (`server/internal/web/static/vendor/`).

Vocal detection is off until you turn it on. It then downloads models that are not part of Kanade and are **for non-commercial use only**: see [the guide](docs/guide.md#vocal-detection).
