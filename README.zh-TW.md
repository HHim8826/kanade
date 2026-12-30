[English](README.md) | **繁體中文**

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/cover-dark.webp">
  <img src="docs/images/cover.webp" width="960" alt="Kanade：私人、自架的音樂庫：下載、整理、存進自己的雲端，隨處播放。">
</picture>

# Kanade（奏）

[![最新版本](https://img.shields.io/github/v/release/HHim8826/kanade)](https://github.com/HHim8826/kanade/releases/latest)
[![CI](https://github.com/HHim8826/kanade/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/HHim8826/kanade/actions/workflows/ci.yml)

私人、自架的音樂庫。Kanade 幫你下載音樂、整理成專輯，檔案存在你自己的儲存空間，再從電腦或手機的瀏覽器播放。

- **存在自己的地方**：Google Drive、OneDrive、Cloudflare R2 或其他 S3 服務，或伺服器上的資料夾、NAS。伺服器只保留播放快取。
- **輕量**：單一個 Go 執行檔，以 1.5 GB 記憶體的 VPS 為準設計。
- **四種語言**：繁體中文、简体中文、English、日本語。

**[功能](#功能)** · **[截圖](#截圖)** · **[安裝](#安裝)** · **[使用說明](docs/guide.zh-TW.md)** · **[開發](docs/development.zh-TW.md)**

![Material 3 Expressive 的首頁：正在播放的歌與最近播放](docs/images/zh-TW/home.webp)

Kanade 是給一個人用的：另外新增的帳號看到的是同一份曲庫、收藏和播放記錄。Android App 還在計畫中；現在可以把網頁加到手機的主畫面，開起來和 App 一樣。

## 功能

### 取得音樂

- **下載**磁力連結、`.torrent` 檔與 RSS 訂閱，可以設規則自動下載。要哪些檔案由你挑選；下載太大、伺服器放不下時會分批進行。
- **上傳**：從瀏覽器上傳檔案、資料夾或 zip，或貼上音檔、zip 的直接連結。
- **丟進收件匣**：放進 Google Drive 的 `Kanade/inbox` 資料夾，就會自動匯入。
- **留在原處**：已經放在資料夾、bucket 或 OneDrive 的收藏可以原位、只讀匯入，之後的新檔案也會自動加入。

### 整理

- 讀取標籤並判斷文字編碼；整軌映像依 CUE 分軌，其他無損格式轉成 FLAC。
- 掃描圖、CUE 和 log 跟著專輯保存，掃描圖在專輯頁以圖庫瀏覽。
- 從 MusicBrainz 或貼上的 VGMdb 頁面取得資料；一次編輯一張或多張專輯，也可以分類。
- 「A & B」「角色（CV：聲優）」這類名稱，經你確認後拆成各自的歌手；同一位歌手有兩種寫法時，也可以合併成一位。
- 專輯可以關聯所屬的動畫、遊戲或書籍（以 [Bangumi](https://bgm.tv) 的資料為準），並標註每首歌的用途：片頭曲、片尾曲、插曲。
- 「**待整理**」集中需要你看一下的項目。每一次修改都有紀錄，也都能撤回。

### 播放

- 佇列、隨機、循環、無縫播放、書籤、睡眠定時、鎖定畫面控制與鍵盤快捷鍵。
- 同步歌詞（來自檔案、LRC 或 [LRCLIB](https://lrclib.net)），也可以用一句歌詞找歌。
- 十段均衡器，以及依曲目或專輯平衡音量。
- 全曲庫隨機播放會略過伴奏與短版；也可以只放有人聲的歌，由伺服器自動判斷。
- **省流模式**以 Opus 128 kbit/s 串流，流量約為 FLAC 的六分之一。
- **你的裝置**：在這裡接續另一台正在播的佇列，或把一台裝置當成另一台的遙控器。
- 廣播劇從上次停下的地方繼續。

### 收藏與回顧

- 收藏、歌單，以及依規則挑歌的智慧歌單。
- 以實際聽的時間計算的聆聽統計：年度熱圖、任意期間的排行與趨勢、年度回顧圖卡，可以匯出 CSV 或 JSON。
- 連結帳號後，正在聽的歌會顯示在你的 Discord 狀態；也可以從專輯頁管理 Bangumi 收藏。

### 變成你的樣子

- 三種介面風格（經典、Material 3 Expressive、Neural Expressive）、三種配色、淺色與深色。兩種 Expressive 風格可以跟著播放中的封面變色。
- 自訂站名與圖示。
- 用密碼或 passkey 登入。

### 支援的格式

| | 格式 |
|---|---|
| 照原檔保存 | FLAC、MP3、AAC（M4A）、Ogg Vorbis、Opus |
| 無損轉成 FLAC | WAV、AIFF、APE、TAK、WavPack、TTA、ALAC |
| 不支援 | DSD、WMA 與其他有損格式 |

## 截圖

<table>
<tr>
<td width="50%" valign="top"><img src="docs/images/zh-TW/album.webp" alt="Neural Expressive 深色的專輯頁：音質、分類、作品與 Bangumi 收藏"><br>專輯，連同它的作品與 Bangumi 收藏</td>
<td width="50%" valign="top"><img src="docs/images/zh-TW/now-playing.webp" alt="Neural Expressive 深色的播放頁：同步歌詞，光暈是封面的顏色"><br>正在播放：同步歌詞與跟著封面變色的光暈</td>
</tr>
<tr>
<td width="50%" valign="top"><img src="docs/images/zh-TW/stats.webp" alt="Material 3 Expressive 的聆聽統計：年度熱圖"><br>一年的聆聽</td>
<td width="50%" valign="top"><img src="docs/images/zh-TW/year-card.webp" alt="年度回顧圖卡：時數、每月分布、最常聽的專輯、歌手與歌"><br>可以下載分享的年度回顧圖卡</td>
</tr>
<tr>
<td width="50%" valign="top"><img src="docs/images/zh-TW/search.webp" alt="搜尋一個詞：最佳結果、歌曲、專輯與歌詞"><br>搜尋，歌詞裡的句子也找得到</td>
<td width="50%" valign="top"><img src="docs/images/zh-TW/smart-playlist.webp" alt="智慧歌單：規則和挑出的歌"><br>智慧歌單和它挑出的歌</td>
</tr>
<tr>
<td width="50%" valign="top"><img src="docs/images/zh-TW/equalizer.webp" alt="Material 3 Expressive 深色的音量平衡與十段均衡器"><br>音量平衡與均衡器</td>
<td width="50%" valign="top"><img src="docs/images/zh-TW/tasks.webp" alt="任務：下載、做種與匯入"><br>下載與匯入</td>
</tr>
</table>

![手機：Material 3 Expressive 的首頁、Neural Expressive 的播放頁（深色）、經典的專輯頁](docs/images/zh-TW/phone.webp)

手機上的三種風格：Material 3 Expressive、Neural Expressive 與經典。

圖中的曲庫是虛構的：專輯、歌手、歌詞、封面和作品都是為了截圖編出來的。

## 安裝

需要一台 Linux 伺服器（amd64 或 arm64）與 root 權限。最好有 https 網域：passkey 一定要 https，連線 Google Drive 也比較簡單。只有 IP 位址也能用。

```bash
curl -fsSL https://github.com/HHim8826/kanade/releases/latest/download/kanade.sh -o kanade.sh
sudo bash kanade.sh
```

腳本會把 Kanade 裝到 `/opt/kanade`、設定開機啟動，並詢問要不要安裝 aria2（BT 下載用）與 FFmpeg（轉檔用），最後顯示網址和管理員密碼。想[先核對腳本、不經詢問安裝，或經由 GitHub 代理下載](docs/guide.zh-TW.md#安裝)，請看使用說明。

**裝好之後：**

1. 打開網址並登入。
2. 到「設定 → 音樂存放」連線 [Google Drive](docs/guide.zh-TW.md#google-drive)，或新增[其他存放音樂的地方](docs/guide.zh-TW.md#音樂存在哪裡)。
3. 到「任務」新增下載、上傳音樂或訂閱 RSS。

**之後的管理**：`sudo kanade-manager` 會開啟選單，每一項也都可以直接下指令：

| 指令 | 用途 |
|---|---|
| `kanade-manager update` | 更新 Kanade 與腳本。會先備份資料庫，新版啟動不了就換回舊版。 |
| `kanade-manager backup`／`restore` | 備份資料庫，或還原其中一份。 |
| `kanade-manager password` | 重設密碼。 |
| `kanade-manager config` | 修改網址、連接埠或前面的代理。 |
| `kanade-manager status`／`log` | 查看是否在執行，以及記錄。 |
| `kanade-manager uninstall` | 解除安裝。除非你另外確認，否則資料會留著。 |

[所有指令](docs/guide.zh-TW.md#kanade-manager)

## 文件

| 文件 | 內容 |
|---|---|
| [使用說明](docs/guide.zh-TW.md) | 連線儲存空間、Discord 與 Bangumi；搬移檔案；備份；`kanade-manager` |
| [開發](docs/development.zh-TW.md) | 程式碼的配置、建置、測試、發佈 |
| [決策](docs/decisions.md)、[後端設計與 API](docs/backend-design.md)、[變更紀錄](docs/changelog.md) | 為什麼這樣設計、伺服器怎麼運作、每一版改了什麼 |

## 授權

[AGPL-3.0](LICENSE)。如果你提供修改過的 Kanade 給其他人使用，請一併提供它的原始碼。內附的 Preact 與 htm 維持各自的授權（`server/internal/web/static/vendor/`）。

人聲偵測預設關閉。開啟後會下載不屬於 Kanade、**僅限非商業使用**的模型，詳見[使用說明](docs/guide.zh-TW.md#人聲偵測)。
