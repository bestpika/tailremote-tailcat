# TailRemote Tailcat

TailRemote Tailcat 是獨立的遠端桌面啟動器。雙方各執行一份啟動器，透過 Tailcat 建立加密連線，在瀏覽器操作遠端桌面。
被控端沿用相容的 [TailRemote 官方執行檔](https://github.com/LewisOrton/tailremote)，不需要維護一份修改過的 TailRemote。

**首版 `2026.355.1` 待實機驗收。** 尚未完成跨網路桌面實測，請先參閱相容性限制。

## 選擇連線方式

| 使用情境                  | 方式                      | 主控端需要什麼                      |
| ------------------------- | ------------------------- | ----------------------------------- |
| 雙方都不想登入 Tailscale  | Tailcat 連線碼            | 啟動器及瀏覽器                      |
| 使用自己 Tailnet 內的裝置 | tsnet 私人 HTTPS 網址     | 可存取該 Tailnet 的網路環境及瀏覽器 |
| 想透過 HTTPS 網址邀請對方 | Funnel 配對頁搭配 Tailcat | 啟動器及瀏覽器，免登入 Tailscale    |

被控端使用 tsnet 或 Funnel 時，需授權 Tailscale 節點。Funnel 還需 Tailnet 允許公開服務。可同時選取三種入口；Funnel 預設關閉，只供配對。純瀏覽器 Tailcat 方案留待日後驗證。

## 使用流程

1. **被控端**開啟啟動器，選擇「分享這台電腦」。確認要沿用的 TailRemote，或由啟動器取得並驗證相容的官方可攜版。
2. 選擇連線方式。啟動器檢查 Direct Network 的存取範圍，準備完成後才提供連線碼或網址。
3. **主控端**依上表開啟連線。使用 Tailcat 時，主控端只需啟動器，無須下載 TailRemote 主機程式。
4. 被控端確認連線對象。授權成功後，主控端在瀏覽器操作 TailRemote。請勿把連線碼、邀請連結或 Direct Token 貼到公開議題。
5. 被控端選擇「停止分享」以撤銷邀請、結束通道並還原設定。只關閉管理分頁不代表已停止分享。

解壓縮後執行 `tailremote-tailcat`（Windows 為 `.\tailremote-tailcat.exe`），在本機管理頁輸入終端機顯示的兩分鐘登入碼。
請保留第一個終端機。再次執行 `gui` 可取得新碼；`gui --no-browser` 僅顯示網址及登入碼。

也可從命令列操作。被控端先確認下方的防火牆限制，執行 `tailremote-tailcat serve --tailcat`，再開另一個終端機執行
`tailremote-tailcat invite --tailcat`。主控端用 `tailremote-tailcat connect` 貼上邀請，並在本機管理頁登入。
被控端以 `tailremote-tailcat status` 查看要求，比對公鑰指紋後執行 `tailremote-tailcat approve <要求識別碼>`。
主控端選「開啟桌面」。結束時被控端執行 `tailremote-tailcat stop`。其他指令見[操作設計](docs/DESIGN.md)。

## 開發與相容性

- 以 Go 開發，管理網頁內嵌於執行檔。可獨立複製、建置及發布本儲存庫；不依賴相鄰的 TailRemote 原始碼。
- 初查基準為 [TailRemote v2.3.2](https://github.com/LewisOrton/tailremote/releases/tag/v2.3.2)
  和 [Tailcat v0.7.0](https://github.com/tailscale/tailcat/tree/v0.7.0)。這些版本尚未通過端對端測試。
- 使用 Go 1.27.2，在儲存庫根目錄執行 `go build .`，以 `go run . version` 核對版號。發布工具另需 Python 3.11 以上及 Git。
- Windows、macOS 與 Linux 須分別驗證。官方主機的可攜版、桌面環境、系統權限及簽章機制因平台而異。

執行 `go vet ./...` 及 `go test ./...` 可在離線環境檢查已下載相依套件的專案。
另可設定環境變數 `TRTC_NETWORK_TEST=1` 後執行 `go test -run TestTailcatNetwork -count=1 -v .`。
此測試使用實際 Tailcat 網路及模擬主機，在同機驗證配對、HTTP、雙向 UDP 與撤銷，不會分享桌面或變更防火牆。

### 被控端限制

目前僅接受 Windows x64 官方 v2.3.2，檢查執行檔雜湊和 Authenticode 簽章。先偵測執行中的主機；
找不到時可明確選擇 PATH 中的 `TailRemote.exe` 或下載官方 ZIP 到 `%AppData%\tailremote-tailcat\2.3.2`。可攜版仍共用上游設定。

分享前須由管理員為實際的 `TailRemote.exe` 設定輸入封鎖規則 `TailRemoteTailcatIsolation`，涵蓋所有設定檔、位址、介面與 TCP 埠。
例如先核對完整執行檔路徑，在系統管理員 PowerShell 執行下列命令。此規則會阻擋該程式所有外部 TCP 連線，請避免用於需要 LAN 直連的主機。

```powershell
$exe = (Resolve-Path "$env:APPDATA\tailremote-tailcat\2.3.2\TailRemote\TailRemote.exe").Path
if ($exe -and (Test-Path -LiteralPath $exe)) {
  New-NetFirewallRule -Name TailRemoteTailcatIsolation -DisplayName TailRemoteTailcatIsolation `
    -Direction Inbound -Action Block -Protocol TCP -Program $exe
}
```

啟動器不修改防火牆。首次取得可攜版後若回報 `DIRECT_EXPOSED`，請檢查上述規則並從另一台裝置確認無法存取 Direct。
停止分享只還原本次開啟的 Direct；上游可能共用服務，因此保留主機程序。異常退出後會檢查 `restore.json`。
設定已變更或還原條件不明時會回報 `RESTORE_PENDING`，請在 TailRemote 確認 Direct 已關閉後重新啟動。

## 版號規則

啟動器版號採用 `{西元年}.{當年日序}.{更版次數}`。例如 2026 年 12 月 21 日是當年第 355 天，當天第二次發布的版號為 `2026.355.2`。
計算方式見[專案規格](SPEC.md#版號規則)。

## 自動發布

第一版為 `2026.355.1`。維護者推送 `v{版號}` 標籤（例如 `git push origin v2026.355.1`）後，GitHub Actions 會執行檢查、測試、編譯與打包。
所有目標成功後才建立公開的 [GitHub Release](https://github.com/bestpika/tailremote-tailcat/releases)。
Windows 提供 ZIP，macOS 和 Linux 提供 tar.gz，各含 x64 與 ARM64 兩種架構，另附原始碼及 SHA-256 校驗清單。詳見[發布規格](SPEC.md#標籤自動發布)。

本機可用 `python scripts/release.py --check v2026.355.1` 檢查標籤，移除 `--check` 會將目前提交的發行檔放入空的 `dist/`。
CI 在 Linux 以 `CGO_ENABLED=0` 交叉編譯。下載後可用 `sha256sum -c SHA256SUMS.txt` 核對整套發行檔，或用 PowerShell `Get-FileHash` 比對單一檔案。

## 文件

| 文件                         | 內容                                       |
| ---------------------------- | ------------------------------------------ |
| [專案規格](SPEC.md)          | 功能範圍、連線架構、安全要求、相容性與驗收 |
| [操作設計](docs/DESIGN.md)   | GUI、CLI、配對、停止與錯誤處理             |
| [介面規格](docs/API_SPEC.md) | 管理與配對邊界、上游 API、WebRTC 封包路徑  |
| [OpenAPI](openapi.yaml)      | 啟動器管理及配對的 HTTP 介面               |
| [工作清單](docs/PLAN.md)     | 待辦與必要測試                             |
| [開發交接](docs/MEMORY.md)   | 已確認決策、待驗證假設及上游查核位置       |
| [變更紀錄](CHANGELOG.md)     | 文件與功能異動                             |

## 授權

本專案採用 [GNU Affero General Public License 第 3 版](LICENSE)，僅限第 3 版（`AGPL-3.0-only`）。
發布時應提供對應版本的完整原始碼及建置資訊，並讓遠端使用者可由網頁取得對應原始碼。

[Tailcat](https://github.com/tailscale/tailcat/blob/v0.7.0/LICENSE) 採 BSD-3-Clause。
散布時須保留其著作權、授權條款與免責聲明。TailRemote 及其他第三方元件各自適用原授權。
