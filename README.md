# TailRemote Tailcat

TailRemote Tailcat 是獨立的遠端桌面啟動器。雙擊執行檔會開啟 Fyne 桌面視窗，可在視窗內分享這台電腦、連線到其他電腦或核准連線。
使用 Tailcat 時，雙方各執行一份啟動器建立加密連線。核准後，主控端在瀏覽器操作原版 TailRemote 遠端桌面。
被控端沿用相容的 [TailRemote 官方執行檔](https://github.com/LewisOrton/tailremote)，不需要維護一份修改過的 TailRemote。

**目前只有規格與設計文件。** 尚無可執行檔、可用指令或已通過驗證的支援平台。以下流程是預定行為。

## 選擇連線方式

| 使用情境                  | 方式                      | 主控端需要什麼                      |
| ------------------------- | ------------------------- | ----------------------------------- |
| 雙方都不想登入 Tailscale  | Tailcat 連線碼            | 啟動器及瀏覽器                      |
| 使用自己 Tailnet 內的裝置 | tsnet 私人 HTTPS 網址     | 可存取該 Tailnet 的網路環境及瀏覽器 |
| 想透過 HTTPS 網址邀請對方 | Funnel 配對頁搭配 Tailcat | 啟動器及瀏覽器，免登入 Tailscale    |

被控端使用 tsnet 或 Funnel 時，需授權 Tailscale 節點。Funnel 還需 Tailnet 允許公開服務。三種入口預計可同時開啟；Funnel 預設關閉，只供配對。純瀏覽器 Tailcat 方案留待日後驗證。

## 預定使用流程

1. **被控端**開啟啟動器，選擇「分享這台電腦」。確認要沿用的 TailRemote，或由啟動器取得並驗證相容的官方可攜版。
2. 選擇連線方式。啟動器檢查既有連線與網路隔離，需要管理員權限時先列出變更並請求授權。若可能中斷他人連線或無法確保隔離，就不啟動分享。
3. **主控端**將完整 Tailcat 連線碼或 Funnel 邀請連結手動貼入啟動器。這兩種方式都無須取得主機程式。使用 tsnet 私人網址時，直接在有權限的裝置上開啟瀏覽器。
4. 雙方比對身分或公鑰指紋。被控端選擇「允許一次」或「拒絕」。核准後，主控端在瀏覽器操作遠端桌面，也可透過啟動器的「開啟桌面」手動開啟。
5. 被控端可按「立即中斷」結束本次控制，或按「停止全部分享」撤銷邀請、結束通道並還原設定。主控端關閉遠端桌面分頁不會停止被控端的分享。

Tailcat 連線碼有效 **10 分鐘**，Funnel 邀請有效 **5 分鐘**，各限用一次。重新產生會使同一入口的舊邀請失效。一次只受理一人，核准最多等候 **60 秒**，且不超過邀請效期。中斷後須重新核准，使用連線碼或邀請連結時請索取新的一份。請勿公開連線碼、邀請連結或 Direct Token。

## 本機操作與復原

無參數啟動或執行 `tailremote-tailcat gui` 會開啟桌面視窗，管理操作不需瀏覽器或 WebView。介面示例見[操作設計](docs/DESIGN.md)。

桌面視窗與命令列共用 Go 核心。操作已在執行的啟動器時，透過本機程序間通訊（IPC）共用狀態：Windows 使用具名管道（Named Pipe），macOS 與 Linux 使用 Unix Domain Socket。啟動器不開設管理用的網路連接埠。

由命令列維持分享時，可開啟桌面視窗管理同一份連線，關閉附加視窗後分享仍會繼續。若由視窗維持分享，關閉時會先要求確認。異常退出後，下次啟動會檢查待還原項目，不會自動恢復分享。

遠端桌面沿用 TailRemote 的 HTTP API。經 Tailcat 連線時，啟動器會為本次桌面建立僅限本機的臨時代理，瀏覽器須取得一次性授權。只有明確啟用 Funnel 時，啟動器才公開配對頁與配對 API。

啟動器與官方可攜版均採手動更新，不變更使用者自行安裝的版本。一般設定使用 JSON。資料位置與復原規則見[專案規格](SPEC.md)。遇到問題時，可從「關於」匯出已移除敏感資訊的診斷檔。

## 開發與相容性

- 以 Go 和 [Fyne](https://docs.fyne.io/started/quick/) 開發。建置桌面版需準備 C 編譯器及目標平台的圖形開發環境。可獨立複製、建置及發布本儲存庫；不依賴相鄰的 TailRemote 原始碼。
- 首版規劃使用 [Tailcat v0.7.0](https://github.com/tailscale/tailcat/tree/v0.7.0) 與現有的 Go 1.27.2 工具鏈。尚無 `go.mod`，實際建置命令與相依版本須經驗證。
- 主機介面以 [TailRemote v2.3.2](https://github.com/LewisOrton/tailremote/releases/tag/v2.3.2) 為查核基準。Tailcat v0.7.0 的官方文件列出 UDP 轉送介面，仍須實測跨網路桌面、媒體封包大小及中繼效能。
- Windows、macOS 與 Linux 須分別驗證。官方主機的可攜版、桌面環境、系統權限及簽章機制因平台而異。

## 版號規則

啟動器版號採用 `{西元年}.{當年日序}.{更版次數}`。例如 2026 年 12 月 21 日是當年第 355 天，當天第二次發布的版號為 `2026.355.2`。
計算方式見[專案規格](SPEC.md#版號規則)。

## 自動發布

第一版為 `2026.355.1`。維護者推送 `v{版號}` 標籤（例如 `git push origin v2026.355.1`）後，GitHub Actions 會執行檢查、測試、編譯與打包。
所有目標成功後才建立公開的 [GitHub Release](https://github.com/bestpika/tailremote-tailcat/releases)。
Windows 提供 ZIP，macOS 和 Linux 提供 tar.gz，各含 x64 與 ARM64 兩種架構，另附原始碼及 SHA-256 校驗清單。詳見[發布規格](SPEC.md#標籤自動發布)。

## 文件

| 文件                         | 內容                                        |
| ---------------------------- | ------------------------------------------- |
| [專案規格](SPEC.md)          | 功能範圍、連線架構、安全要求、相容性與驗收  |
| [操作設計](docs/DESIGN.md)   | GUI、CLI、配對、停止與錯誤處理              |
| [介面規格](docs/API_SPEC.md) | 本機 IPC、配對、上游 API 與 WebRTC 封包路徑 |
| [OpenAPI 草案](openapi.yaml) | 選用的 Funnel 配對 API                      |
| [工作清單](docs/PLAN.md)     | 待辦與必要測試                              |
| [開發交接](docs/MEMORY.md)   | 已確認決策、待驗證假設及上游查核位置        |
| [變更紀錄](CHANGELOG.md)     | 文件與功能異動                              |

## 授權

本專案採用 [GNU Affero General Public License 第 3 版](LICENSE)，僅限第 3 版（`AGPL-3.0-only`）。
發布時應提供對應版本的完整原始碼及建置資訊，並讓遠端使用者可由網頁取得對應原始碼。

[Tailcat](https://github.com/tailscale/tailcat/blob/v0.7.0/LICENSE) 採 BSD-3-Clause。
散布時須保留其著作權、授權條款與免責聲明。TailRemote 及其他第三方元件各自適用原授權。
