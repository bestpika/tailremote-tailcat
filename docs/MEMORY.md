# 開發交接

## 目前狀態

首版 `2026.355.1` 已實作，待實機驗收。先閱讀[專案規格](../SPEC.md)、[工作清單](PLAN.md)與[介面規格](API_SPEC.md)。

Windows x64 已驗證 CLI 與 Edge 管理頁共用執行個體、一次性登入、錯誤邀請及停止操作。
已核對官方可攜版下載、解壓縮、SHA-256、Authenticode 和快取重用。從 PowerShell 7 啟動時，驗證程序只載入 Windows PowerShell 系統模組。
同機實際 Tailcat 直連搭配模擬主機，已驗證公鑰核准、HTTP、雙向 UDP、1,200 位元組封包與工作階段回收。
另以官方 v2.3.2 ZIP 的網頁搭配模擬回覆，在 Edge 確認送出 offer 並經 Tailcat 收到 ICE 連線檢查封包。尚未驗證完整交握或桌面首幀。

專案目前暫放在 TailRemote 目錄下，日後由維護者自行移出。兩者是獨立的 Git 儲存庫。
只在 `bestpika/tailremote-tailcat` 內提交；不得依賴父目錄、建立子模組、修改外層忽略規則或將本專案加入外層版本控制。

## 已確認決策

- `tailremote-tailcat`：獨立 Go 啟動器，GUI 與 CLI 共用核心。主控端與被控端使用相同程式。採 `AGPL-3.0-only`。
- 啟動器採用 `{西元年}.{當年日序}.{更版次數}`，詳見[版號規則](../SPEC.md#版號規則)。
- 維護者推送 `v{版號}` 標籤時自動發布 Windows、macOS、Linux 各兩種架構的壓縮檔。
- 首版採本機網頁、繁中、一次一人、前景執行及臨時授權。選用可由現有 Go 1.27.2 建置的 Tailcat v0.7.0，禁止自動升級工具鏈。
- 部署的「B + C」意指優先偵測並可沿用相容主機，必要時下載及驗證官方可攜版。僅主控時無須取得主機。
- 連線保留 Tailcat、tsnet 私人入口及 Funnel 公開配對三種方式，須考慮同時開啟。
- Funnel 的「A」意指以主控端啟動器完成配對及 Tailcat 傳輸。「B3」是未來的純瀏覽器研究，與部署代號無關。
- 零修改上游是設計目標。若隔離或傳輸受阻，先記錄證據並討論，不直接修改 TailRemote 原始碼。

## 尚待確認與驗證

- 首版六個目標均建置啟動器。被控端僅開放 Windows x64 官方 v2.3.2，需預先設定防火牆，其他目標僅提供主控端功能。
- 初查環境為 Windows x64、Go 1.27.2。Tailcat v0.8.0 的模組宣告 Go 1.27.4。執行模組相關指令前留意工具鏈自動下載，未經同意不得安裝或升級。
- Tailcat 與 tsnet 共用 `go.mod` 中鎖定的 Tailscale Go 相依套件。官方未承諾 Tailcat 的 API 或協定穩定。
- 尚未證實異網路桌面、tsnet UDP、Funnel 配對交接、三入口共存及 Windows Direct 隔離。上游 Direct 設定會持久化，且本機管理狀態可能包含完整分享秘密。
- 不假設各平台都有相同 CLI、可攜版或權限機制。Linux 主機初查以 Omarchy／Hyprland 為主。

## 上游查核位置

以下連結固定至初查版本，方便移出父目錄後繼續核對。

| 查核項目                      | 參考資料                                                                                                                                                                                                                                                                                 |
| ----------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 為何採外部整合                | [上游議題 #5](https://github.com/LewisOrton/tailremote/issues/5)、[安全說明](https://github.com/LewisOrton/tailremote/blob/v2.3.2/SECURITY.md)                                                                                                                                           |
| Windows 主機啟停、Direct 設定 | [Cli.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/cli/Cli.cpp)、[CliService.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/cli/CliService.cpp)、[Host.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/Host.cpp) |
| 驗證與工作階段                | [HostAuth.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/HostAuth.cpp)、[HostSessionRoutes.cpp](https://github.com/LewisOrton/tailremote/blob/v2.3.2/windows/host/HostSessionRoutes.cpp)                                                                         |
| 初始協商與延後開啟音訊        | [session.js](https://github.com/LewisOrton/tailremote/blob/v2.3.2/web/session.js)、[app.js](https://github.com/LewisOrton/tailremote/blob/v2.3.2/web/app.js)                                                                                                                             |
| 動態 UDP 與 SDP               | [tailrtc.c](https://github.com/LewisOrton/tailremote/blob/v2.3.2/tailrtc/src/tailrtc.c)、[sdp_answer.c](https://github.com/LewisOrton/tailremote/blob/v2.3.2/tailrtc/src/sdp_answer.c)                                                                                                   |
| 上游測試方式                  | [release_smoke.py](https://github.com/LewisOrton/tailremote/blob/v2.3.2/tests/e2e/release_smoke.py)                                                                                                                                                                                      |
| Tailcat 能力與限制            | [官方說明](https://github.com/tailscale/tailcat/tree/v0.8.0)、[安全模型](https://github.com/tailscale/tailcat/blob/v0.8.0/SECURITY.md)、[Go 模組](https://github.com/tailscale/tailcat/blob/v0.8.0/go.mod)                                                                               |
| 網域與服務政策                | [tsnet](https://tailscale.com/docs/features/tsnet)、[Funnel](https://tailscale.com/docs/features/tailscale-funnel)                                                                                                                                                                       |
