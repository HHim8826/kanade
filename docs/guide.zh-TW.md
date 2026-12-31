[English](guide.md) | **繁體中文**

# Kanade 使用說明

怎麼把 Kanade 連到你的儲存空間與帳號，以及之後怎麼照顧它。它能做什麼、怎麼用一行指令安裝，請看 [README](../README.zh-TW.md)。

- [安裝](#安裝)
- [網址與登入](#網址與登入)
- [語言](#語言)
- [音樂存在哪裡](#音樂存在哪裡)：[Google Drive](#google-drive)、[資料夾或 NAS](#資料夾或-nas)、[Cloudflare R2 或其他 S3 服務](#cloudflare-r2-或其他-s3-服務)、[OneDrive](#onedrive)、[搬移檔案](#搬移檔案)
- [下載](#下載)
- [連結的帳號](#連結的帳號)：[Discord](#discord)、[Bangumi](#bangumi)
- [人聲偵測](#人聲偵測)
- [備份](#備份)
- [`kanade-manager`](#kanade-manager)

## 安裝

```bash
curl -fsSL https://github.com/HHim8826/kanade/releases/latest/download/kanade.sh -o kanade.sh
sudo bash kanade.sh
```

腳本會做這些事：

- 把適合這台機器的版本裝到 `/opt/kanade`，資料放在 `/opt/kanade/data`。
- 以系統帳號 `kanade` 在 systemd、OpenRC 或 SysV init 下執行，並設定開機啟動。這些都沒有時（例如容器裡）就在背景執行，有 cron 時用 `@reboot` 開機啟動。
- 經你同意後，從系統套件安裝 aria2 與 FFmpeg。系統套件裡都沒有時（RHEL 系列、Amazon Linux），改用放在 `/opt/kanade/tools` 的靜態版本，其中 FFmpeg 要下載約 150 MB。
- 建立管理員帳號，設一組隨機密碼並顯示一次。

**想先核對腳本**，把同一個 release 的 `SHA256SUMS` 下載到旁邊，再執行：

```bash
sha256sum -c --ignore-missing SHA256SUMS
```

**連 GitHub 很慢時**（中國大陸），在網址前面加上代理，例如 `https://ghproxy.net/https://github.com/HHim8826/kanade/releases/latest/download/kanade.sh`。腳本下載其他檔案時，會詢問要不要用同一個代理。

**不經詢問安裝**，適合自動化：

```bash
sudo env KANADE_YES=1 \
  KANADE_PUBLIC_URL=https://music.example.com \
  KANADE_TRUSTED_PROXY=cloudflare \
  bash kanade.sh install
```

其他設定列在 [`scripts/kanade.sh`](../scripts/kanade.sh) 的開頭，例如 `KANADE_INIT=systemd|openrc|sysv|none` 與 `KANADE_LANG=en`。

## 網址與登入

**可以的話請用 https。** 用網域把 Kanade 放在 Cloudflare Tunnel、Caddy 或 Nginx 後面。passkey 只能在 https 下使用；用純 http 時，密碼是明文傳送的。

**告訴 Kanade 前面是哪一種代理**：執行 `kanade-manager config` 設定。Kanade 只相信這個代理轉送的訪客位址，下面的次數限制就是依這個位址計算。

**輸錯密碼有次數限制**：15 分鐘內，同一個位址最多 5 次（IPv6 整個 /64 算一個），所有位址合計最多 30 次。達到合計上限表示有人在猜密碼，在解除之前：

- 只有曾經在這裡登入過的瀏覽器能用密碼登入。
- passkey 照常可用。
- 已經登入的頁面仍然可以改密碼或新增 passkey。

## 語言

每個瀏覽器各自選，在登入頁或「設定 → 外觀 → 語言」：繁體中文、简体中文、English、日本語，或跟隨瀏覽器。沒選過的瀏覽器顯示繁體中文。切換時音樂不會停，正在輸入的內容也會留著。

這些不會翻譯：

- 你的曲庫：歌名、歌手、歌單，以及 `inbox/重複` 這類資料夾名稱。
- v0.4.0 以前的修改紀錄。
- aria2、FFmpeg 或雲端服務傳回的技術訊息。

## 音樂存在哪裡

這一節的設定都在「設定 → 音樂存放」。每個地方可以當成下面其中一種：

| | 存放位置 | 只讀來源 |
|---|---|---|
| 用途 | 新匯入的音樂存在這裡 | 原位匯入已經在那裡的音樂 |
| Kanade 會做什麼 | 寫入、搬移、刪除自己的檔案 | 只讀取。在 Kanade 刪除歌曲時，原檔會留著 |
| 可用的服務 | Google Drive、資料夾或 NAS、R2 或 S3、OneDrive | 資料夾或 NAS、R2 或 S3、OneDrive |

新匯入的音樂要存到哪裡，在頁面最上方選。每種服務都由 Kanade 自己連線，不需要另外安裝任何東西。Kanade 寫入的每個檔案都會核對 SHA-256。

只讀來源可以指定一個分類，從它匯入的專輯會自動放進去。曲庫的專輯可以依檔案所在的位置篩選，篩選後全選，就能一次整理以前匯入的專輯。

### Google Drive

Kanade 透過你自己在 Google Cloud 建立的 OAuth 用戶端存取 Drive，所以你的音樂和登入都不會經過別人。設定頁會一步步帶你建立，約 10 分鐘，也會顯示要登記的重新導向網址。

- **有 https 網域**：授權後 Google 會自動帶你回到 Kanade。
- **用 IP 位址**：登記 `http://localhost/oauth/google/callback`。授權後瀏覽器會停在打不開的 localhost 頁面，把那個網址複製下來，貼回 Kanade。

放進 Drive 裡 `Kanade/inbox` 的檔案會自動匯入。

### 資料夾或 NAS

填入伺服器上的路徑。

- **權限**：當存放位置時，`kanade` 帳號要能寫入（`sudo chown -R kanade: /mnt/nas/kanade`，SMB 與 NFS 則用掛載的 `uid=` 選項）；當只讀來源時，要能讀取。
- **路徑**：systemd 服務把 `/usr`、`/boot`、`/etc` 視為唯讀；`/mnt`、`/srv`、`/media` 都可以用。
- **NAS 沒有掛載時**：存放位置裡有一個 `.kanade-store` 檔，找不到它就不會寫入，以免寫到底下的本機磁碟。只讀來源突然變空時，會當成沒有掛載，而不是檔案都被刪除。
- **開機時等 NAS 掛載好**：執行 `sudo systemctl edit kanade`，加上

  ```ini
  [Unit]
  RequiresMountsFor=/mnt/nas
  ```

### Cloudflare R2 或其他 S3 服務

1. 在 Cloudflare 打開「R2 → 管理 API 權杖」，建立只限定你那個 bucket 的權杖：存放位置選「物件讀取和寫入」，只讀來源選「物件唯讀」。
2. 在 Kanade 填入 Access Key ID、Secret Access Key、S3 API 端點（`https://<帳戶 ID>.r2.cloudflarestorage.com`）、bucket 名稱，以及裡面的資料夾。

Bucket 保持私有，每次讀取都由伺服器簽章。大檔案上傳中斷後可以續傳。刪除的檔案會移到 bucket 裡的 `.kanade-trash/`，保留 30 天。請給 Kanade 一個專用的資料夾，不要讓其他程式寫進去。之後要更換金鑰，按「更新金鑰」；新的金鑰會先試過能用才換上。

### OneDrive

和 Google Drive 一樣，Kanade 使用你自己註冊的應用程式。

1. 到 [Microsoft Entra 的「應用程式註冊」](https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade)新增註冊，帳戶類型選個人與組織帳戶。
2. 新增 **Web** 重新導向 URI：`https://<你的網址>/oauth/onedrive/callback`，設定頁會顯示。用 IP 位址時是 `http://localhost/oauth/onedrive/callback`，再把瀏覽器最後停住的網址貼回來。
3. 在「憑證及秘密」新增用戶端密碼，複製它的**值**。
4. 在 Kanade 新增 OneDrive、登入，然後選擇資料夾。

Kanade 要求的權限是 `Files.Read`（只讀來源）或 `Files.ReadWrite`（存放位置），不用另外加 API 權限，也不需要系統管理員同意。只讀來源的歌曲在匯入時逐首下載，播放時從 OneDrive 串流。中國的 OneDrive（世紀互聯）和美國政府雲也能用。

用戶端密碼最長 24 個月，過期後按「更新用戶端密碼」換新的。

### 搬移檔案

- **整個位置**：在那個位置的那一行按「搬移到…」。
- **某些專輯**：在專輯選單選「搬移檔案到…」，或選取多張專輯後選「搬移檔案…」。

每個檔案都會先複製過去並核對 SHA-256，曲庫才改從新位置讀取；15 分鐘後，舊檔移到原位置的垃圾桶。進度在「任務」頁；目的地連不上或空間不夠時會自動再試。只讀來源的檔案不會搬。

存放位置在這些情況下不能移除：曲庫還有檔案在裡面、正在把檔案搬進去，或資料庫備份存在那裡。

## 下載

在「任務 → 新增下載」貼上磁力連結、選擇 `.torrent` 檔，或給一個音檔、zip 的直接連結。「任務 → RSS 訂閱」可以訂閱來源，並用規則自動下載符合的項目。各種上限在「設定 → 下載與服務」。

- **一次處理好幾個**：連結可以每行貼一個，`.torrent` 檔可以一次選多個；「RSS 訂閱」按「選取」就能勾選多個條目一起下載。有兩個以上的下載在等你選檔案時，按「一起確認」：一次決定全部的專輯分組（依標籤、每個資料夾一張、整份合集一張），個別的下載可以另外設定或換檔案，然後一起開始。
- **到來源的網站搜尋**：在條目上方輸入關鍵字，再按那個網站的「站內搜尋」。RSS 網址裡有 `q`、`keyword`、`search` 這類參數時會自動認得；其他網站在來源的「編輯」裡填「站內搜尋網址」，把關鍵字的位置寫成 `{keyword}`，例如 `https://example.org/search/{keyword}/rss`。
- **很大的下載**：超過伺服器的暫存空間（預設 2 GB，可以調整）時會分批進行，每一批匯入並清掉之後才下載下一批。
- **做種**：達到你設定的分享率或時間就停止，以先達到的為準。在那之前，檔案會留在伺服器上。
- **不會碰到你的區網**：貼上的連結和 RSS 裡的連結都不能連到伺服器自己，也不能連到私人位址。如果要讓它們連到家裡的 NAS，打開「允許從區網下載」。

## 連結的帳號

這一節的設定都在「設定 → 連結的帳號」。每個服務都要用你自己建立的應用程式，回呼網址也各不相同，頁面上會顯示，可以直接複製。

### Discord

把你正在聽的歌顯示成 Discord 狀態「正在聽 Kanade」。狀態由伺服器更新，你的裝置不用安裝任何東西。

1. 在 [Discord Developer Portal](https://discord.com/developers/applications) 建立應用程式，名稱填 Kanade。
2. 為它開啟 **Discord Social SDK**：填好 *Getting Started* 表單即可，不用下載任何東西。
3. 在 **OAuth2 → Redirects** 加入 `https://<你的網址>/oauth/discord/callback`。
4. 把 Client ID 與 Client Secret 填到 Kanade，再連結你的帳號。

歌名旁邊要顯示什麼由你選：歌手、專輯、進度、封面。封面用專輯的 Bangumi 條目圖片；你也可以改用 Kanade 自己的封面，透過專為 Discord 產生的公開網址提供。暫停最多顯示 10 分鐘，沒有播放時不會連線。

Discord 只在 Social SDK 的文件裡說明這個權限，所以之後可能會改變做法。

### Bangumi

從專輯頁管理你的 [Bangumi](https://bgm.tv) 收藏：狀態、評分、標籤、吐槽。

1. 在 [bgm.tv/dev/app](https://bgm.tv/dev/app) 建立應用程式，回調地址填 `https://<你的網址>/oauth/bangumi/callback`。
2. 把 App ID 與 App Secret 填到 Kanade，再連結你的帳號。

只有兩種情況會改動你的收藏：在專輯的收藏對話框按下儲存，或綁定專輯時勾選了「綁定時加入我的 Bangumi 收藏」。播放和瀏覽都不會改動。

## 人聲偵測

在「設定 → 播放 → 人聲偵測」，預設關閉。開啟後，伺服器會分析每一首歌，分出有人聲、純伴奏、清唱與說話，全曲庫隨機播放就可以只放有人聲的歌。判斷錯的歌，用歌曲選單的「人聲判定…」更正。這項功能需要 FFmpeg。

開啟時會從 [essentia.upf.edu](https://essentia.upf.edu/models.html) 下載 Essentia 的 YAMNet 與它的人聲／伴奏分類器，並核對 SHA-256。模型的著作權屬於 Universitat Pompeu Fabra 的 Music Technology Group，以創用 CC「姓名標示-非商業性」授權：**僅限非商業使用**。它們不是 Kanade 的一部分。

## 備份

資料庫裡有你的歌單、收藏、播放記錄、修改紀錄，以及已連結服務的金鑰。音樂檔案不在裡面。

- **每天**：伺服器把它複製到 Google Drive 的 `Kanade/backups`，或你在「設定 → 音樂存放 → 資料庫備份」選的位置的 `backups` 資料夾。保留最近 14 份，資料夾裡的其他檔案不會動。
- **每次更新前**：`kanade-manager` 會在 `data/backups/` 留一份，這種備份保留最近 5 份。
- **手動**：`sudo kanade-manager backup`。

**還原**：把要還原的那一份放進 `data/backups/`，再執行 `sudo kanade-manager restore`。目前的資料庫會先存一份。

備份裡有金鑰與密碼雜湊，請放在只有你能讀取的地方。

## `kanade-manager`

`sudo kanade-manager` 會開啟選單，也可以直接下指令：

| 指令 | 用途 |
|---|---|
| `install` | 安裝 Kanade。 |
| `update` | 用 `SHA256SUMS` 核對下載的檔案、備份資料庫，再換上新版。新版啟動不了就換回舊版；資料庫如果已經升級，也一併換回備份。即使 Kanade 已經是最新版，也會更新 `kanade-manager` 本身。 |
| `uninstall` | 保留資料，除非你輸入 `DELETE`；這只會刪除 Kanade 自己建立的東西：資料庫、設定、備份、快取、沒完成的下載。資料目錄裡的音樂資料夾會列出來並留著，要再輸入 `DELETE MUSIC` 才會刪除。 |
| `status`、`start`、`stop`、`restart` | `status` 也會顯示是否開機啟動。 |
| `log [-f]` | 查看記錄；加上 `-f` 會持續顯示。 |
| `autostart [on\|off]` | 是否開機啟動。不加參數時顯示目前設定並詢問。 |
| `password` | 重設密碼，隨機或自訂。該帳號的所有登入都會結束。 |
| `config` | 修改公開網址、監聽位址，以及前面的代理（Cloudflare，或這台機器上的 Nginx、Caddy）。 |
| `backup`、`restore` | 見[備份](#備份)。 |
| `tools` | 之後再安裝 aria2 與 FFmpeg。 |
| `language [zh-Hant\|zh-Hans\|en\|ja]` | 腳本自己的語言，新安裝時用系統的語言。任何指令加上 `--lang en`，只有那一次用別的語言。 |
| `version`、`help` | 版本與說明。 |
