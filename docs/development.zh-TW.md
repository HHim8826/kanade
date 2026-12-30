[English](development.md) | **繁體中文**

# 開發 Kanade

- [目錄](#目錄)
- [建置與執行](#建置與執行)
- [測試](#測試)
- [發佈](#發佈)
- [設計摘要](#設計摘要)

## 目錄

| 路徑 | 內容 |
|---|---|
| `server/` | Go 服務（`kanade`）：API、匯入、儲存（Drive、資料夾、S3 與 R2、OneDrive）、aria2 下載、串流快取、聆聽統計，以及內嵌的網頁端 |
| `server/internal/web/static/` | 網頁端（Preact 與 htm，不需要建置），網址在 `/app/` |
| `server/internal/web/static/locales/` | 網頁端的翻譯，以程式碼裡的繁體中文原文當鍵（[D17](decisions.md)） |
| `server/internal/reason/` | 用戶端依代碼、以自己的語言顯示的錯誤 |
| `server/scripts/check-web.mjs` | 檢查網頁端的語法、匯入與翻譯 |
| `server/scripts/webtest/` | 瀏覽器測試 |
| `server/scripts/upload-folder.py` | 從命令列上傳資料夾，也是用戶端上傳方式的參考 |
| `scripts/kanade.sh` | 安裝與管理腳本（`kanade-manager`） |
| `.github/workflows/` | `ci.yml` 用於推送與 pull request，`release.yml` 用於版本標籤 |
| `docs/` | 這一頁、[使用說明](guide.zh-TW.md)、[決策](decisions.md)、[後端設計與 API](backend-design.md)、[變更紀錄](changelog.md) |

## 建置與執行

需要 Go 1.27 以上。純 Go（不用 cgo），可以交叉編譯成 linux/amd64 與 linux/arm64。

```bash
cd server
go build -o bin/kanade ./cmd/kanade

export KANADE_DATA=/path/to/data          # 資料庫、設定、暫存、快取；以 0700 權限建立
./bin/kanade config set public_url https://music.example.com
./bin/kanade config set listen 127.0.0.1:8080
printf '%s\n' 'a long password' | ./bin/kanade user add admin
./bin/kanade serve
```

**設定**在資料目錄的 `config.json`，用 `kanade config` 查看。`serve` 的參數（`-listen`、`-public-url`、`-aria2`）只在這次執行蓋過設定。網頁上改的設定（快取與暫存大小、下載上限、做種、Drive 同步）存在資料庫，立即生效。

**資料庫**在服務執行中也可以用 `kanade backup FILE` 複製。

**aria2** 依序在執行檔旁邊、`$KANADE_ARIA2` 或 `aria2` 設定、原始碼目錄的 `tools/aria2/`、`PATH` 尋找。找不到時不能下載。

**FFmpeg** 在 `$KANADE_FFMPEG`、資料目錄旁的 `tools/ffmpeg/bin/`、`PATH` 尋找，旁邊要有 `ffprobe`。找不到時，要轉檔或分軌的檔案會等著，省流模式、音量平衡與人聲偵測也不能用。

## 測試

```bash
cd server
go vet ./... && go test ./...
node scripts/check-web.mjs
cd scripts/webtest && npm ci && node run.mjs [part]
```

瀏覽器測試會用 FFmpeg 產生示範曲庫、啟動 Kanade，在 Chrome 檢查各頁面：淺色與深色的 axe-core 無障礙檢查、鍵盤與焦點、主要操作流程、四種語言，以及頁面出現後沒有內容被推動。不指定部分時，全部同時執行。

推送到 main 與 pull request 時，CI 會跑以上全部（Go 測試開 race detector），另外還有 gofmt、shellcheck、actionlint 與安裝腳本的測試。

## 發佈

推送版本標籤後，GitHub Actions 會先跑 CI，再建置並發佈安裝腳本下載的檔案：`kanade-linux-amd64.tar.gz`、`kanade-linux-arm64.tar.gz`、`kanade.sh`、涵蓋這三個檔案的 `SHA256SUMS`，以及 `VERSION`。

```bash
git tag v1.2.3 && git push origin v1.2.3
```

- 標籤含連字號（`v1.2.3-rc1`）時發佈成 pre-release，`latest` 會略過它。
- 手動執行 workflow 會建置同樣的檔案，但只當成 artifact，不發佈。
- 被標記的 commit 沒有通過 CI 就不會發佈。

## 設計摘要

- Google Drive 透過它的 REST API 存取（D1），OneDrive 透過 Microsoft Graph，S3 與 R2 由 Kanade 自己簽章請求，不經過 rclone。
- 每個檔案上傳後都以 SHA-256 核對。
- 每次向 Drive 請求約要 0.6 秒，所以播放時會在背景把整首歌抓到本機快取（D7），接下來可能會播的歌也會先讀好開頭幾秒。
- 聆聽統計計算實際聽到的時間，切成 15 分鐘的區段，所以任何時區的「一天」都加得起來。
- 一切以 1.5 GB 記憶體的 VPS 為準。

細節從[決策](decisions.md)與[後端設計](backend-design.md)開始看。
