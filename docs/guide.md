**English** | [繁體中文](guide.zh-TW.md)

# Kanade user guide

How to connect Kanade to your storage and accounts, and how to look after it. For what it can do and how to install it in one line, see the [README](../README.md).

- [Installing](#installing)
- [The address and signing in](#the-address-and-signing-in)
- [Language](#language)
- [Where the music is kept](#where-the-music-is-kept): [Google Drive](#google-drive), [a folder or a NAS](#a-folder-or-a-nas), [Cloudflare R2 or another S3 service](#cloudflare-r2-or-another-s3-service), [OneDrive](#onedrive), [moving files](#moving-files)
- [Downloads](#downloads)
- [Linked accounts](#linked-accounts): [Discord](#discord), [Bangumi](#bangumi)
- [Vocal detection](#vocal-detection)
- [Backups](#backups)
- [`kanade-manager`](#kanade-manager)

## Installing

```bash
curl -fsSL https://github.com/HHim8826/kanade/releases/latest/download/kanade.sh -o kanade.sh
sudo bash kanade.sh
```

What the script does:

- Installs the release for the machine in `/opt/kanade`, with the data in `/opt/kanade/data`.
- Runs it as the system account `kanade` under systemd, OpenRC or SysV init, started at boot. Where there is none of these, as in a container, it runs in the background, and cron's `@reboot` starts it when cron is there.
- Installs aria2 and FFmpeg if you agree, from the system's packages. Where those have neither (RHEL and its relatives, Amazon Linux), it uses static builds in `/opt/kanade/tools`; FFmpeg's is a 150 MB download.
- Makes an administrator with a random password and shows it, once.

**To check the script before running it**, download `SHA256SUMS` of the same release beside it and run:

```bash
sha256sum -c --ignore-missing SHA256SUMS
```

**Where GitHub is slow** (mainland China), put a proxy in front of the address, for example `https://ghproxy.net/https://github.com/HHim8826/kanade/releases/latest/download/kanade.sh`. The script asks for the same proxy for its own downloads.

**Without questions**, for automation:

```bash
sudo env KANADE_YES=1 \
  KANADE_PUBLIC_URL=https://music.example.com \
  KANADE_TRUSTED_PROXY=cloudflare \
  bash kanade.sh install
```

The top of [`scripts/kanade.sh`](../scripts/kanade.sh) lists the other settings, such as `KANADE_INIT=systemd|openrc|sysv|none` and `KANADE_LANG=en`.

## The address and signing in

**Use https where you can.** Put Kanade behind Cloudflare Tunnel, Caddy or Nginx with a domain. Passkeys work only over https, and over plain http your password is sent unencrypted.

**Tell Kanade which proxy is in front**, with `kanade-manager config`. Only that proxy is believed about a visitor's address, which the limits below go by.

**Wrong passwords are limited**: 5 in 15 minutes from one address (an IPv6 /64 counts as one), and 30 from all addresses together. Reaching the second limit means someone is guessing. Until it passes:

- A password works only in a browser that has signed in here before.
- Passkeys work as usual.
- A page already signed in can still change the password or add a passkey.

## Language

Each browser chooses its own, on the sign-in page or under **Settings → Appearance → Language** (设置 → 外观, 設定 → 外観): English, 日本語, 繁體中文, 简体中文, or the browser's. A browser that never chose shows Traditional Chinese. Changing it does not stop the music or lose what you were typing.

Some things are not translated:

- Your library: titles, artists, playlists, and folder names such as `inbox/重複`.
- Entries of the edit history from before v0.4.0.
- Technical messages passed on from aria2, FFmpeg or a cloud service.

## Where the music is kept

Everything here is under **Settings → Music storage**. A place is one of two kinds:

| | Storage | Read-only source |
|---|---|---|
| What it is for | New imports are kept here | Music that is already there is imported where it is |
| What Kanade does there | Writes, moves and deletes its own files | Only reads. Deleting a song in Kanade leaves its file |
| Which services | Google Drive, a folder or NAS, R2 or S3, OneDrive | A folder or NAS, R2 or S3, OneDrive |

Choose where new imports go at the top of the page. Kanade talks to each service itself; there is nothing else to install. Every file it writes is checked by its SHA-256.

A read-only source can name a category, which albums imported from it go into. The library's albums can be filtered by where their files are; selecting them all then sorts out what was imported before.

### Google Drive

Kanade reaches Drive through an OAuth client of your own in Google Cloud, so your music and your sign-in pass through nobody else. The settings page leads you through making it, about 10 minutes, and shows the redirect address to register.

- **With an https domain**, Google sends you back to Kanade by itself.
- **With an IP address**, register `http://localhost/oauth/google/callback`. After you agree, the browser stops at a localhost page that does not open: copy its address and paste it into Kanade.

Files put in `Kanade/inbox` in your Drive are imported by themselves.

### A folder or a NAS

Give the path on the server.

- **Permissions**: the `kanade` account must be able to write there for storage (`sudo chown -R kanade: /mnt/nas/kanade`, or the mount's `uid=` option for SMB and NFS), or read there for a source.
- **Paths**: the systemd service sees `/usr`, `/boot` and `/etc` as read-only. `/mnt`, `/srv` and `/media` are fine.
- **When the NAS is not mounted**: storage holds a `.kanade-store` file, and while that is missing nothing is written to the disk beneath. A source that suddenly looks empty is taken for unmounted, not emptied.
- **To wait for the mount at boot**: run `sudo systemctl edit kanade` and add

  ```ini
  [Unit]
  RequiresMountsFor=/mnt/nas
  ```

### Cloudflare R2 or another S3 service

1. In Cloudflare, open **R2 → Manage API tokens** and create a token limited to your bucket: *Object Read & Write* for storage, *Object Read only* for a source.
2. Give Kanade the Access Key ID, the Secret Access Key, the S3 API endpoint (`https://<account ID>.r2.cloudflarestorage.com`), the bucket, and a folder in it.

The bucket stays private: the server signs every read. Large uploads resume after an interruption. Deleted files go to `.kanade-trash/` in the bucket for 30 days. Give Kanade a folder of its own that no other program writes to. To replace the keys later, press **Update key**; the new ones are tried before they are kept.

### OneDrive

As with Drive, Kanade uses an app you register yourself.

1. In [Microsoft Entra → App registrations](https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade), make a new registration for personal and work accounts.
2. Add a **Web** redirect URI: `https://<your address>/oauth/onedrive/callback`. The settings page shows it. With an IP address it is `http://localhost/oauth/onedrive/callback`, and you paste the address the browser stops at.
3. Under **Certificates & secrets**, add a client secret and copy its *value*.
4. Add the OneDrive in Kanade, sign in, and choose the folder.

Kanade asks for `Files.Read` for a source or `Files.ReadWrite` for storage. There are no API permissions to add and no administrator to ask. A source's songs are fetched one by one when they are imported, and streamed from OneDrive when played. China's OneDrive (21Vianet) and the US government cloud work too.

A client secret lasts 24 months at most. When it expires, press **Update client secret**.

### Moving files

- **Everything in one place**: press **Move to…** on that place's row.
- **Some albums**: choose **Move files to…** in an album's menu, or select several albums and choose **Move files…**.

Each file is copied and its SHA-256 checked before the library reads it from the new place. The old copy goes to its own place's trash 15 minutes later. **Tasks** shows how far it is, and a destination that is offline or full is tried again by itself. Files of a read-only source are never moved.

Storage cannot be removed while the library has files there, while files are being moved into it, or while the database is backed up there.

## Downloads

Under **Tasks → Add download**, give a magnet link, a `.torrent` file, or a direct link to an audio file or a zip. **Tasks → RSS feeds** follows feeds, and its rules can download what matches by themselves. The limits are under **Settings → Downloads and service**.

- **Several at once**: paste links one a line, or choose several `.torrent` files; in **RSS feeds**, press **Select** and download the items you tick. When more than one waits for you to choose its files, **Choose together** sets how all of them go into albums (by their tags, an album for each folder, or each download as one collection), with another way or other files for any one of them, and starts them.
- **Searching a feed's site**: type in the box above the items and press the site's button. It is there by itself when the RSS address has a parameter like `q`, `keyword` or `search`. For another site, edit the source and give its **Site search address**, with `{keyword}` where the words go: `https://example.org/search/{keyword}/rss`.
- **Large downloads** go in batches when they are bigger than the server's temporary space (2 GB unless you change it): each is imported and cleared before the next.
- **Seeding** stops at the ratio or the time you set, whichever comes first. The files are kept on the server until then.
- **Your local network is safe from links**: links you paste and links from feeds never reach the server itself, nor private addresses. If they are to reach a NAS at home, turn on **Allow downloads from the local network**.

## Linked accounts

Everything here is under **Settings → Linked accounts**. Each service needs an app of your own and has its own callback address, which the page shows to copy.

### Discord

Shows what you play as your status, "Listening to Kanade". The server sets it, so there is nothing to install on your devices.

1. In the [Discord Developer Portal](https://discord.com/developers/applications), create an application named Kanade.
2. Turn on the **Discord Social SDK** for it: fill in its *Getting Started* form. There is nothing to download.
3. Under **OAuth2 → Redirects**, add `https://<your address>/oauth/discord/callback`.
4. Put its Client ID and Client Secret into Kanade, and link your account.

You choose what is shown beside the title: the artist, the album, the progress, the cover. The cover is the picture of the album's Bangumi entry or, if you choose so, Kanade's own through a public address made for Discord. A pause shows for 10 minutes at most, and nothing is connected while nothing plays.

Discord documents this permission only for its Social SDK, so it may change how it works.

### Bangumi

Lets you manage your [Bangumi](https://bgm.tv) collection of an album (status, rating, tags, comment) from its page.

1. Create an application at [bgm.tv/dev/app](https://bgm.tv/dev/app) with the callback `https://<your address>/oauth/bangumi/callback`.
2. Put its App ID and App Secret into Kanade, and link your account.

Your collection changes only when you save it in an album's collection dialog, or link an album with **Add it to my Bangumi collection when linking** ticked. Playing and browsing change nothing there.

## Vocal detection

Under **Settings → Playback → Vocal detection**, off until you turn it on. The server listens to each song and tells songs with vocals from instrumentals, a cappella and speech, so that shuffling the library can play only songs with vocals. Where it is wrong, correct it with **Vocal detection…** in the song's menu. It needs FFmpeg.

Turning it on downloads Essentia's YAMNet and its voice/instrumental classifier from [essentia.upf.edu](https://essentia.upf.edu/models.html) and checks their SHA-256. They are © Music Technology Group, Universitat Pompeu Fabra, under a Creative Commons Attribution-NonCommercial license: **for non-commercial use only**. They are not part of Kanade.

## Backups

The database holds your playlists, favorites, history, edits and the keys of your linked services. The audio files are not in it.

- **Every day**, the server copies it to `Kanade/backups` in Google Drive, or to the `backups` folder of a place you choose under **Settings → Music storage → Database backup**. The 14 latest are kept; other files there are left alone.
- **Before every update**, `kanade-manager` makes a copy in `data/backups/` and keeps the 5 latest of those.
- **By hand**: `sudo kanade-manager backup`.

**To restore**, put the copy in `data/backups/` and run `sudo kanade-manager restore`. The present database is saved first.

A backup holds keys and the password hash. Keep it where only you can read it.

## `kanade-manager`

`sudo kanade-manager` opens a menu. The same things as commands:

| Command | What it does |
|---|---|
| `install` | Installs Kanade. |
| `update` | Checks the download against `SHA256SUMS`, backs up the database and replaces Kanade. If the new version does not start, the old one comes back, with the backup if the database had been upgraded. It also updates `kanade-manager` itself, even when Kanade is up to date. |
| `uninstall` | Keeps the data unless you type `DELETE`, which removes only what Kanade made: database, settings, backups, caches, unfinished downloads. Music folders inside the data folder are listed and stay, unless you then type `DELETE MUSIC`. |
| `status`, `start`, `stop`, `restart` | `status` also says whether it starts at boot. |
| `log [-f]` | Shows the log; `-f` follows it. |
| `autostart [on\|off]` | Starts at boot or not. Without an argument it shows the setting and asks. |
| `password` | Resets a password, random or your own. Every sign-in of that account ends. |
| `config` | Changes the public address, the listen address, and the proxy in front (Cloudflare, or Nginx or Caddy on this machine). |
| `backup`, `restore` | See [Backups](#backups). |
| `tools` | Installs aria2 and FFmpeg later. |
| `language [zh-Hant\|zh-Hans\|en\|ja]` | The language of the script itself. A new installation starts in the system's. `--lang en` with any command speaks another just this once. |
| `version`, `help` | The version, and this list. |
