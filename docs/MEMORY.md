# 開發交接

## 目前狀態

首版 `2026.355.1` 目前只有規劃文件。先閱讀[專案規格](../SPEC.md)、[工作清單](PLAN.md)與[介面規格](API_SPEC.md)。操作細節與 OpenAPI 仍是提案，不可據此宣稱能力已實測。

專案目前暫放在 TailRemote 目錄下，日後由維護者自行移出。兩者是獨立的 Git 儲存庫。
只在 `bestpika/tailremote-tailcat` 內提交；不得依賴父目錄、建立子模組、修改外層忽略規則或將本專案加入外層版本控制。

## 已確認決策

- `tailremote-tailcat`：獨立 Go 啟動器，GUI 與 CLI 共用核心。主控端與被控端使用相同程式。採 `AGPL-3.0-only`。
- 啟動器採用 `{西元年}.{當年日序}.{更版次數}`，詳見[版號規則](../SPEC.md#版號規則)。
- 維護者推送 `v{版號}` 標籤時自動發布 Windows、macOS、Linux 各兩種架構的壓縮檔。
- Fyne 桌面視窗負責本機管理。無參數啟動或執行 `gui` 直接開啟主視窗，分享、連線、核准及停止在視窗內完成。瀏覽器顯示 TailRemote 遠端桌面及 Funnel 公開配對頁。
- 同一程序直接呼叫 Go 核心。跨程序只允許本機同一使用者透過 IPC 操作既有執行個體，Windows 使用 Named Pipe，macOS 與 Linux 使用 Unix Domain Socket。啟動器不提供管理 Web API。
- [OpenAPI 草案](../openapi.yaml)只涵蓋預設關閉的 Funnel 配對交換。主機管理及遠端桌面沿用 TailRemote 的 HTTP 介面。
- 擁有核心的前景程序負責清理。關閉附加 GUI 不影響 CLI 分享；關閉擁有核心的 GUI 時如有活動須先確認。異常退出後檢查未完成的還原，絕不自動恢復分享。
- 首版採臺灣正體中文、臨時核准與手動更新，不提供常駐服務、無人值守或永久授權。使用平台慣用目錄、JSON 設定與系統保護的節點身分，不用資料庫。
- 被控端只沿用已驗證且能保護既有連線的主機，必要時取得分版本存放的官方可攜版。僅主控時無須取得主機。不更新使用者自行安裝的版本。
- Tailcat、tsnet 私人入口與 Funnel 可同時開啟。三者共用一個待審或控制名額，核准最多 60 秒且不得超過邀請效期。完整 Tailcat 連線碼有效 10 分鐘，Funnel 邀請有效 5 分鐘，各限用一次。重新產生使該入口舊邀請失效。
- Funnel 採手動貼上完整連結，不註冊自訂網址協定。主控端啟動器完成配對後透過 Tailcat 傳輸，以每次連線專用的本機代理及一次性授權開啟桌面。純瀏覽器 Tailcat WebAssembly 列為未來研究。
- 零修改上游是設計目標。若隔離或傳輸受阻，先記錄證據並討論，不直接修改 TailRemote 原始碼。

## 尚待確認與驗證

- 驗證主視窗關閉行為、CLI 指令、IPC 雙方身分與執行個體清理，詳見[操作設計](DESIGN.md)與[介面規格](API_SPEC.md)。
- 依 [Fyne 建置需求](https://docs.fyne.io/started/quick/) 核對各平台及架構的 C 編譯器、圖形開發環境、繁中顯示、Windows 縮放與 macOS Retina。
- 初查環境為 Windows x64、Go 1.27.2。首版選 Tailcat v0.7.0，其模組宣告 Go 1.27.1；v0.8.0 宣告 Go 1.27.4。尚未驗證整體建置。禁止自動下載工具鏈，未經同意不得安裝或升級。
- Tailcat 與 tsnet 共用 Tailscale Go 相依套件，必須核對實際解析出的版本。官方未承諾 Tailcat 的 API 或協定穩定。
- 優先實測本機 ICE、雙向 UDP、DERP 中繼及瀏覽器一次性授權交付。Tailcat v0.7.0 文件列出 `OnUDP`、`DialUDPPort` 及 1,232 位元組上限。另須查驗 tsnet UDP、Funnel 等候與三入口共存。
- Windows Direct 一般模式監聽所有 IPv4 介面並同步防火牆，TailRTC 動態 UDP 也可能綁定所有介面。驗證 IPv4、IPv6、異常退出及復原期間的隔離。Direct 設定會持久化，本機管理狀態可能包含完整分享秘密。
- Windows v2.3.2 的 `offer` 可能移除不同 `clientId` 的連線。讀取 `connections` 與 `sessions` 不保證查詢後無人連入；無法保障他人連線時禁止沿用該主機。
- 不假設各平台都有相同 CLI、可攜版或權限機制。Linux 主機初查以 Omarchy／Hyprland 為主。

## 上游查核位置

以下連結固定至初查版本，方便移出父目錄後繼續核對。

| 查核項目                      | 參考資料                                                                                                                                                                                                                                                                                            |
| ----------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 為何採外部整合                | [上游議題 #5](https://github.com/LewisOrton/tailremote/issues/5)、[安全說明](https://github.com/LewisOrton/tailremote/blob/v2.3.2/SECURITY.md)                                                                                                                                                      |
| Windows 主機啟停、Direct 設定 | [Cli.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/cli/Cli.cpp)、[CliService.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/cli/CliService.cpp)、[Host.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/Host.cpp)            |
| 驗證與工作階段                | [HostAuth.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/HostAuth.cpp)、[HostSessionRoutes.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/HostSessionRoutes.cpp)                                                                                    |
| 初始協商與延後開啟音訊        | [session.js](https://github.com/LewisOrton/tailremote/blob/v2.3.2/web/session.js)、[app.js](https://github.com/LewisOrton/tailremote/blob/v2.3.2/web/app.js)                                                                                                                                        |
| 動態 UDP 與 SDP               | [tailrtc.c](https://github.com/LewisOrton/tailremote/blob/v2.3.2/tailrtc/src/tailrtc.c)、[sdp_answer.c](https://github.com/LewisOrton/tailremote/blob/v2.3.2/tailrtc/src/sdp_answer.c)                                                                                                              |
| 上游測試方式                  | [release_smoke.py](https://github.com/LewisOrton/tailremote/blob/v2.3.2/tests/e2e/release_smoke.py)                                                                                                                                                                                                 |
| 既有連線與取代行為            | [HostRoutes.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/HostRoutes.cpp#L243-L263)、[HostSessionRoutes.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/HostSessionRoutes.cpp#L247-L262)                                                            |
| Tailcat 能力與限制            | [官方說明](https://github.com/tailscale/tailcat/tree/v0.7.0#go-library)、[安全模型](https://github.com/tailscale/tailcat/blob/v0.7.0/SECURITY.md)、[Go 模組](https://github.com/tailscale/tailcat/blob/v0.7.0/go.mod)、[v0.8.0 工具鏈需求](https://github.com/tailscale/tailcat/blob/v0.8.0/go.mod) |
| 網域與服務政策                | [tsnet](https://tailscale.com/docs/features/tsnet)、[Funnel](https://tailscale.com/docs/features/tailscale-funnel)                                                                                                                                                                                  |
