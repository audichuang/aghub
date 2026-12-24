# go-desktop 原型結論（MyGo v1.0.0-beta.15）

React 基準圖用 verify-desktop-ui 腳本在 headless Chromium 拍（不是 WKWebView，關掉 react-grab 浮鈕）。兩邊都接
這台既有的 aghub-api 2.44.3（`~/.local/bin`，沒在本機編 Rust），資料是 `scripts/real-api.sh` 在暫存 HOME 種的技能。
隔離環境沒有鑰匙圈：更新檢查只回 `uncheckable`（credentials 端點回 503），所以圖裡 pdf 的「有更新」是
轉送層改寫的（`-outdated pdf`），**沒看過真 API 自己回 updateAvailable**。loading／error 由同一轉送層延遲或回 500。
圖在 `.agent-work/go-rewrite/ui-shots`（`react/`、`native/*.side.png`：左 React、中原生、右差異）。
重拍：`scripts/real-api.sh bash -c 'go run ./cmd/uishots -api "$API" -empty-api "$EMPTY_API" -outdated pdf -react <圖> -out <輸出>'`。

## 像素差（1200x800，任一色版差 >16 算不同；淺色 / 深色）

| 狀態     | 不同像素      | 狀態          | 不同像素      |
| -------- | ------------- | ------------- | ------------- |
| 選取技能 | 3.59% / 3.53% | 載入中        | 0.73% / 0.72% |
| 搜尋 doc | 3.41% / 3.34% | 清單 500 錯誤 | 0.89% / 0.87% |
| 沒有技能 | 0.77% / 0.75% | 連不上 API    | 0.24% / 0.24% |

一致的部分：版面尺寸、顏色（取樣點 RGB 相同）、圓角半徑、哪些元件有陰影、圖示、字串、分組與排序、淺深色。

## 看得出的差異

| 差異                                                 | 原因                                                                   | 能修嗎                         |
| ---------------------------------------------------- | ---------------------------------------------------------------------- | ------------------------------ |
| 字形邊緣、部分文字低約 1px（紅點大多是這個）         | 文字排版與柵格化引擎不同                                               | 大致不能；並排 100% 看不太出來 |
| 按鈕寬度差 1-3px；長來源名截斷點差一個字             | 文字量測與 padding 取整                                                | 可逐一調                       |
| 重新整理圖示、清單 spinner 的角度（載入中）          | 兩邊動畫截圖時間點不同                                                 | 不需要                         |
| 淺色下卡片、搜尋框的陰影深 1-4 階（RGB 0-255）       | 參數相同，1-4px 小模糊畫出來較深（推測是模糊算法不同）                 | 可調 alpha 逼近；肉眼看不出    |
| 圓角較方、較順；搜尋框焦點環在轉角較細               | MyGo 在 macOS 寫死 Apple 連續曲線（`continuousCorners`），CSS 是正圓弧 | 不能，框架沒開關               |
| 下拉選單、tooltip、捲軸、其他焦點框；hover／按下動畫 | 用 MyGo 自己畫的樣子；HeroUI 過場沒移植；都**沒比過**                  | 多半可改樣式，未驗證           |
| 紅綠燈位置                                           | 實際開窗一次正常（關閉鈕左上約 16,10）；沒跟 Tauri 版對照              | 改一個數字                     |

## 風險判定

- **視覺 1:1**：這一頁可行。其他頁的表單、對話框、toast、拖放沒試，不能外推工期。
- **繁中輸入法**：MyGo 原始碼有 macOS（NSTextInputClient）與 Windows（WM_IME）實作。無頭測試確認組字中的
  注音不會拿去搜尋、送出後才過濾。**沒用真的注音輸入法打過**，候選窗位置未知。上線前要人試打。
- **Windows**：平台層、中文字型與元件庫在 CI 的 windows-latest 實跑通過（見 `ci/WINDOWS.md`）。中文輸入法、
  實機 HiDPI、滑鼠點系統匣圖示仍未知。
- **長清單**：500 個技能只建立畫面上的 15 列；捲 200 次的版面計算約 10 ms（無頭，不含繪製）。
  真視窗的幀率沒量。列高不固定，捲軸長度是 MyGo 估的。SKILL.md 內文是單一文字元件，超大檔未測。
- **大小**：macOS arm64 23.5 MB（`-s -w` 16.5 MB），Windows amd64 25.5 MB（18.2 MB），不含 aghub-api。
  開窗記憶體約 111 MB（單次取樣）。沒跟 Tauri 版比。
- **框架**：beta 版，API 仍可能變動；需要 Go 1.27.3。

## 平台層（`internal/platform`，對照 `src-tauri/src/lib.rs` 與 `src/lib/menu.ts`）

移植了：macOS 應用程式選單與快捷鍵；Windows 系統匣（顯示／退出，跟系統語言；右鍵開選單、左鍵雙擊開回）、關閉隱藏、
最小化進系統匣；單一實例；`aghub://`（Windows／Linux 每次啟動登錄）；Windows 開機啟動到系統匣；視窗大小位置還原；
淺深色跟隨系統（MyGo 內建）。

開發版的識別是 `aghub-go-dev`（資料夾、單一實例、Run 登錄值），打包時要換。**scheme 仍是 `aghub`**：在裝了 Tauri
版的 Windows 上跑開發版會接走深層連結，下次開 Tauri 版才搶回去。Windows 的行為由 `go-desktop.yml` 用真的 exe 驗
（`ci/windows-smoke.ps1`）。macOS 只開窗一次：系統語言的選單列、第二個實例直接結束、SIGTERM 正常退出。

MyGo 沒有的，與因此和現在不同的地方：

- 首次開窗不會收進工作區（只收還原的視窗），150% 的 1080 列螢幕會蓋住工作列：Windows 上 `platform.Attach` 自己縮。
- 系統匣沒有雙擊事件：500 毫秒內兩次左鍵單擊算雙擊，不讀使用者的雙擊速度。
- 分不出最小化是按鈕還是 Win+D／Win+M／工作列：Windows 上全部收進系統匣（Tauri 版只有自繪的最小化鈕會）。
- macOS 的深層連結靠 .app 的宣告，`go build` 的執行檔收不到。打包設定在 `ci/macos/mygo.json`，指令見 `go-desktop.yml`；產出的
  `Info.plist` 有 `aghub`。**沒有實際登錄、點過連結**：開啟 .app 就會登錄 scheme。正式的識別碼、簽章與 dmg 留給打包。
- 開機啟動的 Run 登錄值名稱與格式是 MyGo 的，和 Tauri 版的 `aghub` 不同名；兩個並存時設定會顯示關閉，關掉也還是會自動啟動。所以每次啟動先把
  舊項目換成 MyGo 的（只換指向這個執行檔的；在工作管理員關掉的維持關閉）。Tauri 版以系統管理員身分執行時會寫進 HKLM，那種沒處理。
- Tauri 版沒有 window-state 外掛，不記視窗位置；原生版會記。

無效的深層連結開回視窗並跳錯誤 toast（冷啟動也是）。**目前是 MyGo 的樣子**（視窗下方中央）；型別已設成 `kit.Toasts` 認得的
`danger`，視窗呼叫它之後就是 HeroUI 的樣子。

等別的票的畫面，接點已備好：

- 有效的深層連結只開回視窗、寫 log（不含網址，MCP 連結可能帶密鑰）。匯入對話框接在 `platform.Links.Receive`。
- 選單的關於／設定／探索技能／管理 MCP 只寫 log。`platform.Attach` 的 `navigate` 給的是 React 的路由字串，接路由的 push 即可。
- 開機啟動的開關在設定頁：讀 `mygo.App.OpenAtLogin()`、寫 `mygo.App.SetOpenAtLogin`。在那之前用 `-autostart on|off`。

主題與語言：啟動時呼叫 `store.Migrate`，把 Tauri 版存在 webview 的值搬進 `store.json` 再套用。**會寫入已安裝版的 `store.json`**（多兩個
欄位，Tauri 版不理會），只搬一次；開發時要用暫存的 `HOME`（Windows 是 `APPDATA`、`LOCALAPPDATA`）執行。

檔案日誌（`internal/platform/log.go`）：行格式、`logConfig` 上限與輪替同 tauri-plugin-log，寫進 MyGo 的 log 目錄，Windows 是
`%APPDATA%\aghub-go-dev\logs`（Tauri 版在 `%LOCALAPPDATA%`）。目標欄一律是 `aghub`。讀取、匯出、清除日誌在設定的日誌分頁。

英文版 Windows 上沒標語言的中文：使用者的語言清單沒有中日韓時用繁中字形（自行選的預設）。

疑似 React／Rust 版問題（照抄或只記錄）：

- 開機啟動的 Run 值沒有給路徑加引號（auto-launch 0.6.0 組成 `路徑 --minimized`），安裝路徑有空白時靠 Windows 逐段猜。原生版有加。
- ⌘F「搜尋」發出 `window-search-requested`，沒有人收，按了沒反應。
- ⌘M 給了「管理 MCP」，和「最小化」同鍵，最小化的快捷鍵被蓋掉。
- `Info.plist` 的 `CFBundleLocalizations` 沒有 `zh-Hant`（原生版的打包設定補上了）。
- `logConfig.max_archives` 是 0 時，tauri-plugin-log 輪替算 `keep_count - 1` 會溢位：debug 版 panic，release 版那次不刪舊檔。原生版照字面不留（只讀原始碼得知，沒實測）。

## 刻意沒做

技能頁的多選與批次列、新增選單、所有對話框（刪除、標籤、複製、管理代理）、來源頁、全部更新／套用／從來源同步、
憑證綁定、更新檢查的 `healError` 提示與重新整理後的 toast、編輯器開啟、
沒有 `sourceUrl` 時由 `source` 推網址。這些按鈕照樣顯示但按了沒反應。

## 外框與頁面接縫（U7）

路由、側欄（可見性、順序、目前頁、專案清單）、連線選單、API 連不上時的整頁錯誤、拖曳區照 `src/App.tsx` 與
`components/` 移植。各頁在 `internal/page/<名稱>`，寫法見 `internal/page/README.md`；技能頁改用
`internal/logic`、`internal/api/query`、`internal/store`。偏好檔讀不了或搬移失敗時只顯示錯誤卡，不用預設值蓋掉。
用真 aghub-api 2.44.3 重拍，選取與搜尋的像素差沒變（3.3–3.6%）。新圖在 `.agent-work/go-rewrite/ui-shots/U7-shell`。

還沒做（畫面上是「Not ported yet」，這句沒翻譯）：推理 Provider 與專案頁、新增專案對話框、切換與管理連線。
`connection-gate.tsx` 的「連線中」與「版本不相容」畫面沒做：原生版還不會自己啟動 API 或切換連線。

toast 的說明、動作按鈕、多行說明在 `cmd/kitgallery` 的 `toast-action`、`toast-lines`、`toast-error`，跟真的 HeroUI
並排比過：不同像素 0.40–0.69%，都是文字低約 1px（圖是 U7-shell 的 `toast-*.side.png`）。不自動關閉看不出畫面差別，
由 `internal/kit/toast_test.go` 斷言。

## 刻意與 React 版不同

外觀照舊，React 版的毛病不搬過來。上面像素差表的「沒有技能」「清單 500 錯誤」「載入中」是修正前量的。括號內是 React
的行為；測試名稱前面是套件。標 ※ 的：行為這裡已有，但守住它的測試還在 `go-pg-project` 分支
（`subagents/leftover_test.go`），併入前沒有測試守著。

| 頁        | 原生版（React）                                                            | 測試                                                                                          |
| --------- | -------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------- |
| 外框      | Windows、Linux 用 Ctrl+, 開設定（只認 Cmd+,）                              | `app.TestShortcutOpensSettings`                                                               |
| 技能      | 空清單主按鈕是翻譯好的「探索技能」（顯示原始鍵名）                         | `app.TestEmptyList`、`app.TestEveryKeyIsTranslated`                                           |
| 技能      | 第一次就讀不到：整頁錯誤卡與重試（顯示成空清單）                           | `app.TestFailedListAndRetry`                                                                  |
| 技能      | 重讀或更新檢查失敗：保留內容，上方顯示原因與重試                           | `app.TestFailedRefreshAndUpdateCheck`                                                         |
| 技能      | 清單未到只轉圈（宣稱沒有技能）                                             | `app.TestLoading`                                                                             |
| 技能      | SKILL.md、檔案樹讀不到：原位置錯誤卡與重試                                 | `app.TestFailedDetail`                                                                        |
| 技能      | 開資料夾、開來源連結失敗：顯示原因                                         | `app.TestOpenFolderFailure`、`app.TestOpenURLFailure`                                         |
| 設定      | 代理讀不到：整頁錯誤卡與重試（「沒有可用的代理」）                         | `settings.TestAgentsThatCannotBeReadSayWhy`                                                   |
| 設定      | 代理開關儲存失敗：toast 附原因（沒有任何提示）                             | `settings.TestAgentSwitchGoesBackWhenRefused`                                                 |
| 設定      | 憑證讀取中轉圈（只畫表頭）                                                 | `settings.TestCredentialsBeingReadSpin`                                                       |
| 設定      | 沒有編輯器：停用的下拉「不可用」（空選單，未翻譯的 Select an item）        | `settings.TestNoEditorsShowsAPlaceholder`                                                     |
| 設定      | 排程狀態讀不到：原因與重試（顯示成關閉、沒跑過）                           | `settings.TestScheduleThatCannotBeReadSaysWhy`                                                |
| 設定      | 日誌只清掉一部分：仍重讀清單與統計（只跳 toast）                           | `settings.TestLogsClearedOnlyPartlySaySo`                                                     |
| 設定      | 日誌輪轉的無效值顯示範圍並擋下儲存（默默忽略輸入）                         | `settings.TestLogRotationSettings`                                                            |
| 覆蓋      | 技能或 MCP 讀不到：原因與重試（少掉那一區，都沒有就顯示空狀態）            | `coverage.TestReadFailureAndRetry`、`coverage.TestServersFailureKeepsSkills`                  |
| 覆蓋      | MCP 讀到才畫表（先畫出缺 MCP 區段的表）                                    | `coverage.TestWaitsForServers`                                                                |
| skills.sh | 搜尋失敗：原因與重試（「無結果」）                                         | `skillssh.TestEmptyAndFailedSearch`                                                           |
| skills.sh | 下一頁失敗：原因與重試（沒有提示）                                         | `skillssh.TestNextPageFailure`                                                                |
| skills.sh | 安裝 lock 讀不到：提示與重試（只是不標「已安裝」）                         | `skillssh.TestLockFailure`                                                                    |
| skills.sh | 安裝中關掉對話框：失敗用 toast 告知，舊結果不出現在下一個對話框            | `skillssh.TestClosedWhilePending`                                                             |
| skills.sh | 切到專案範圍後被隱藏的代理不送出（照送）                                   | `skillssh.TestHiddenPickIsNotInstalledTo`                                                     |
| skills.sh | 安裝請求失敗也重讀（只在成功時重讀）                                       | `skillssh.TestInstallRequestFails`                                                            |
| MCP       | 批次管理代理部分失敗：toast 帶第一個原因（沒有說明）                       | `mcp.TestBulk`                                                                                |
| MCP       | 刪除、編輯部分失敗：列出每個代理的原因，編輯重試只送沒成功的（只報第一個） | `mcp.TestEveryRefusalIsNamed`、`mcp.TestEdit`                                                 |
| MCP       | 匯入部分失敗：說明成敗，只留失敗的代理重試（只報一個錯誤）                 | `mcp.TestImport`                                                                              |
| MCP       | 匯入 JSON 的非整數逾時在前端報錯（送到伺服器）                             | `mcp.TestImport`                                                                              |
| MCP       | 摺疊中的逾時欄位錯誤會展開「進階設定」（按鈕像沒反應）                     | `mcp.TestCreate`                                                                              |
| MCP       | 另一種傳輸類型裡看不見的鍵值錯誤不擋送出                                   | `mcp.TestHiddenPairsDoNotBlock`                                                               |
| MCP       | 剪貼簿匯入沒有可用內容：toast（沒反應）                                    | `mcp.TestEnvFromClipboard`                                                                    |
| MCP       | 重新整理失敗：保留清單，顯示原因與重試                                     | `mcp.TestStates`                                                                              |
| MCP       | 複製目的地讀不到：原因與重試（當成沒裝）                                   | `mcp.TestTransfer`                                                                            |
| MCP       | 複製請求整個失敗：代理列顯示原因（一直轉圈）                               | `mcp.TestTransfer`                                                                            |
| MCP       | 代理列狀態圖示的無障礙文字有翻譯（讀出原始鍵名）                           | `mcp.TestManageAgents`                                                                        |
| 外掛      | 詳情讀取中轉圈、失敗有原因與重試（空白）                                   | `plugins.TestDetailBeingReadSpins`、`plugins.TestDetailFailureSaysWhy`                        |
| 外掛      | 清單、市集、來源重讀失敗：保留舊資料，顯示原因                             | `plugins.TestRefresh`、`plugins.TestMarketFailsAndRetries`、`plugins.TestMarketplaceFailures` |
| 外掛      | 市集讀完前頁尾不顯示數量                                                   | `plugins.TestMarketLoadingIsNotEmpty`                                                         |
| 外掛      | 編輯器清單讀不到：說明原因（只藏起按鈕）                                   | `plugins.TestEditorsThatCannotBeReadSayWhy`                                                   |
| 外掛      | 啟停、複製失敗：顯示原因                                                   | `plugins.TestToggleFailureSaysWhy`、`plugins.TestCopyServer`                                  |
| 外掛      | 更新成功顯示裝到的版本或「已是最新」（舊版號，可能出現 vv1.0.0）           | `plugins.TestUpdate`、`plugins.TestUpdateWithNothingNewer`、`plugins.TestUpdatedTitle`        |
| 外掛      | 解除或重裝中途失敗後重讀                                                   | `plugins.TestFailedUninstallReadsAgain`、`plugins.TestReinstallThatStopsHalfway`              |
| 外掛      | 本機市集資料夾不存在：顯示錯誤（沒反應）；列上按鈕的無障礙名稱帶名稱       | `plugins.TestMarketplaceRows`                                                                 |
| 外掛      | 清單搜尋框的清除鈕看得到、按得到（被欄位切掉）                             | `plugins.TestSearch`                                                                          |
| 子代理    | 建立時沒選代理：除紅框外顯示訊息（寫了但看不到）                           | `subagents.TestCreate`                                                                        |
| 子代理    | 刪除失敗的 toast 附原因；刪除中對話框留著、不能取消                        | `subagents.TestDeletePartly`、`subagents.TestDelete`                                          |
| 子代理    | 複製請求整個失敗：代理列顯示原因（一直轉圈）                               | `subagents.TestTransferRefused`                                                               |
| 子代理    | 搜尋無結果說「沒有符合的資源」（「尚無子代理」）                           | `subagents.TestListAndDetail`                                                                 |
| 子代理    | 重讀失敗：保留清單，顯示原因與重試（沒有提示）                             | `subagents.TestErrorAndRetry`                                                                 |
| 子代理    | 建立、編輯部分失敗：列出代理與原因，建立只重試失敗的（只報一個）           | `subagents.TestCreatePartly`、`subagents.TestEditPartly`                                      |
| 子代理    | 取消或離開後才完成：toast 告知，不跳頁                                     | `subagents.TestCreateCancelledThenFails`、`subagents.TestSavedAfterLeavingStays ※`            |
| 子代理    | 編輯中或顯示中的項目從清單消失：表單保留、詳情回未選取（右側空白）         | `subagents.TestGoneWhileEditing ※`、`subagents.TestGoneWhileShown ※`                          |
| 子代理    | 複製目的地讀不到：原因與重試，停用「複製」（當成沒裝）                     | `subagents.TestTransferDestinationUnread`                                                     |

子代理頁還有三處行為在程式裡、但沒有測試守著：刪除按鈕在刪除中轉圈、複製請求整個失敗後重讀清單、不只一個代理失敗時全部列出。

錯誤原因照 `src/lib/api.ts`：API 有回訊息就顯示訊息，沒有才是 `Request failed with status code …` 加網址（假 API 的 500
沒標成 JSON，截圖裡是後者）。用量（`skills/usage`）讀不到仍不提示，同 React。

還不一樣、不是刻意的：

- 外掛清單搜尋沒照 Fuse 分數排序（`plugins/list.go`）。
- 日誌輪轉的數字欄沒有瀏覽器的上下箭頭。
- 搜尋框清除鈕的無障礙名稱寫死英文 `Clear search`（`kit.go`）。
- 子代理代理列的狀態（圖示、原因）不在無障礙樹裡。修正與測試（`TestOutcomeIconsAreNamed`）都在 `go-pg-project`，
  併入後改列上表。
- 更新檢查、定期檢查、新手導覽在正式版還沒接，按鈕停用並顯示「不可用」。

## 疑似 Rust 問題

`POST skills/open`（`skills/edit` 同樣寫法）回傳 `Result<(), String>`，Rocket 對 `Err` 也回 200、原因放內文，React 版因此當成功。
2.44.3 實測：不存在的路徑回 200 與 `Failed to open folder: …`。原生版以「內文非空」判定失敗。

以下只讀過原始碼、沒有實跑：

- `read_log_stats`（`commands/logging.rs`）只要一行有兩個空白就算一筆日誌，不是日誌格式的行也算進級別統計。
- `add_marketplace` 與 `plugin_error`（`routes/plugins.rs`）只把原因寫進 log，回應只有「Failed to …」，使用者看不到原因。
- `POST /plugins/marketplaces/<name>/update` 一律更新全部市集；註解說 Claude CLI 不收名稱，但 `marketplace_update`
  本來就收 `Option<&str>`（沒有驗證 CLI 本身）。

## 共用元件（internal/kit）

重拍：`PLAYWRIGHT=<playwright-core> cmd/kitgallery/react/build.sh <react>`（真的 HeroUI 元件，在暫存目錄建置），
再 `go run ./cmd/kitgallery -react <react> -out <native>`。圖在 `.agent-work/go-rewrite/ui-shots/U2-kit`。
兩邊同一座標，880x560、淺深各 32 張；不同像素淺色 0.11–4.71%、深色 0.11–3.81%（門檻同上），剩下的多是文字
低約 1px；分組選單與 `select-action` 的浮層也低 1px。
滑鼠開的 `select-open`、`select-action`、`select-narrow` 在 React 圖多一圈焦點環（`defaultOpen` 拍法造成）。
鍵盤與焦點行為的基準是 `react/behaviour.mjs` 在 Chromium 實測，`internal/kit/behaviour_test.go`、`forms_test.go` 照它斷言。

| 用法                  | kit                                                                                                                                                                                                  |
| --------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Button、CloseButton   | `Button`、`SpacedButton`（圖示帶 mr-1.5／mr-2）、`PendingButton`、`IconOnly`、`IconButton`（帶 tooltip）、`CloseButton`                                                                              |
| TextField、Form       | `Field`、`Input`、`TextArea`、`Label`、`Description`、`ErrorText`、`Form`、`Fieldset`                                                                                                                |
| SearchField           | `SearchField`、`SearchFieldSecondary`                                                                                                                                                                |
| Select                | `SelectBox`；`SelectOptions` 可給 `Content`／`Value`（選項與觸發列自訂內容）、`Search`（浮層內搜尋、載入列、查無文字）、`Action`（分隔線下的「新增 token」列）、`NoMark`（app 多數 select 沒有勾號） |
| ListBox               | `ListBox`（單選、多選、打字找選項）、`FollowListBox`（`selectionBehavior="replace"`，焦點到哪選到哪）、`TagGroup`                                                                                    |
| 勾選、開關、切換鈕    | `Checkbox`、`CheckboxMixed`、`CheckboxGroup`、`CheckboxRow`（代理清單的整列勾選）、`Switch`、`ToggleGroup`、`ToggleGroupSurface`                                                                     |
| Tabs、Table           | `Tabs`、`Table`                                                                                                                                                                                      |
| Chip、Avatar 等       | `StatusChip`、`Avatar`、`AvatarImage`（圖片加 fallback）、`Logo`（供應商標誌，深色反相）、`HSeparator`、`VSeparator`、`Spinner`、`SpinnerColor`                                                      |
| Alert、空狀態、錯誤   | `Notice`、`Empty`、`ErrorState`                                                                                                                                                                      |
| 覆蓋層                | `Modal`、`AlertDialog`、`Dropdown`（分組標題、分隔線、勾選項）、`Toasts`／`Toast`                                                                                                                    |
| NumberField 等        | `NumberField`、`InputGroup`、`Link`、`ScrollShadow`、`SecondarySurface`                                                                                                                              |
| Card                  | `Card`、`CardHeader`、`CardTitle`、`CardDescription`、`CardContent`、`CardFooter`                                                                                                                    |
| Accordion、Disclosure | `AccordionGroup`（surface 卡片）、`PlainAccordion`（無底色）、`QuietAccordion`（`hideSeparator`）、`Disclosure`；`FoldItem.Head` 自訂標題列                                                          |
| 其他                  | `KeyValueEditor`、`FloatingBar`                                                                                                                                                                      |

原型頁面仍用舊的 `Select`（系統選單）、`Accordion`、`Alert`，簽名沒動；新頁面用上表。
`ListBox`、`TagGroup`、`SelectBox` 的選項在建立時固定，非同步資料要包 `ui.DynamicOn`；`SelectBox` 的 `Search.Match` 例外，會跟著訊號重算。

`Form(body, submit)` 對應 `<form onSubmit>`：在裡面的 `Input`、`SearchField`、`NumberField`、`InputGroup`、`Checkbox`、`Switch` 按 Enter
會送出，`TextArea`、select、一般按鈕不會，組字中不會。送出鈕要接同一個函式；鈕停用時瀏覽器不送出，頁面的 submit 要自己先擋。
目前假設只有一個視窗。

跟 React 版不同或沒做的：

- `Table`：Tab 逐一走列內按鈕，沒有 React Aria 的方向鍵格線導覽。
- toast 是收合堆疊，沒比對過 hover、滑掉手勢與進出動畫。
- Accordion 分隔線內縮固定 12px（MyGo 沒有百分比 margin／padding 可用在這裡）。
- 沒有 `text-balance`：`Empty` 的說明換行位置不同。
- `SearchField` 的 label 同時當 placeholder 與無障礙名稱；兩者不同時改回傳的 input 的 `Label`。
- `FollowListBox`：原始 HeroUI 再按一次已選項或按 Escape 會清空選取，app 的五處 handler 都忽略空選取，所以原生版直接不清空。
- `Logo` 深色反相只處理 SVG（app 的標誌都是 SVG），點陣圖不反相。
- `Table` 沒有列時的空狀態由 `Table` 最後一個參數畫；`CheckboxRow` 停用時，內容裡的文字要自己再淡一次（HeroUI 淡兩次）。
- `NumberField` 只收整數（app 只用在 port）：React 版打字時收小數點；沒有滾輪增減與按住連發。
- `ListBox` 打字找選項只認 a–z 與 0–9（MyGo 的按鍵事件不帶字元；它自己的 Select、選單也一樣）。
- `SelectBox` 的 `Action` 列被選時，值會先變成內部占位字串再立刻改回；看 `OnChange` 的頁面要讀改回後的值。
- env 編輯器的「從剪貼簿匯入」是頁面自己的按鈕，呼叫 `KeyValues.Set`。
- React 版疑似小毛病（照抄）：SSH alias 選單項的主機位址跟別名黏在同一行。
- React 版的 `ToggleButtonGroup.Separator` 畫在整組左緣（看起來是它的小毛病），原生版沒畫。
- 無效的白底欄位只畫紅框，少了 HeroUI 還留著的淡陰影（淺色才有，肉眼幾乎看不出）。
- 沒做：螢幕閱讀器實測、真的輸入法打字（只有 Tester 的 `Compose`）、開真視窗。Windows 上只跑過單元測試與無頭渲染
  （CI artifact 的 `kit/`），沒和 React 基準逐張比對。

MyGo 的坑（改元件前看）：

- `s.LightDark(a, a)` 回傳一般色，`Pair()` 給零值；拿去混色會變透明或灰。
- `DrawOver` 只在那個元素自己重畫時更新：焦點環要畫在拿焦點的元素上，不能畫在它的子元素。
- `s.Invalid`、`s.Focused` 等狀態只收常數、不能互相套；後面的狀態蓋前面的（Invalid 蓋 Focused）。
- 對一組元件呼叫 `Invalid`，狀態會落在裡面的輸入框，外框的 `s.Invalid` 永遠不生效。所以 `NumberField`、`InputGroup` 回傳
  `GroupElement`：單獨用時呼叫它自己的 `Invalid(func() bool)`，放進 `Field` 時傳 `.Element`，兩種都會畫紅框。
- `Selected()` 會畫主題的選取底色，自訂外觀用 `AccessSelected`。

## 測試對照

`internal/api/testdata` 是真 aghub-api 2.44.3 的回應（說明文字截短），型別要解得出來；更新檢查是
`{"results":[…]}` 物件，也收舊版遠端的裸陣列（同 `src/lib/api.ts`）。`internal/app/testdata/vectors.golden` 由 `gen/vectors.mjs`
跑 React 版自己的 Fuse.js 搜尋、context 成本估算與 `localeCompare` 產生，Go 版要逐筆相同；React 改了要重產。

外掛市集的篩選、分類、排序（`internal/logic/pluginmarket.go`）沒有 lib 函式可呼叫：`gen/plugin-market-cases.mjs`
用假的 React／HeroUI 直接執行原元件，從元素樹讀結果。照抄的疑似問題：標頭的 GitHub 網址比對沒錨定主機名
（`notgithub.com/o/r` 也算 GitHub）；頁尾「已安裝」數看 `installed_scopes`，各列是否已安裝看外掛清單，兩者可能不一致。
