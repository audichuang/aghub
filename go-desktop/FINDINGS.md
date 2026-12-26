# go-desktop 原型結論（MyGo v1.0.0-beta.15）

React 基準圖用 verify-desktop-ui 腳本在 headless Chromium 拍（不是 WKWebView，關掉 react-grab 浮鈕）。兩邊都接
這台既有的 aghub-api 2.44.3（`~/.local/bin`，沒在本機編 Rust），資料是 `scripts/real-api.sh` 在暫存 HOME 種的技能。
隔離環境沒有鑰匙圈：更新檢查只回 `uncheckable`（credentials 端點回 503），所以圖裡 pdf 的「有更新」是
轉送層改寫的（`-outdated pdf`），**沒看過真 API 自己回 updateAvailable**。loading／error 由同一轉送層延遲或回 500。
圖在 `.agent-work/go-rewrite/ui-shots`（`react/`、`native/*.side.png`：左 React、中原生、右差異）。
重拍：`scripts/real-api.sh bash -c 'go run ./cmd/uishots -api "$API" -empty-api "$EMPTY_API" -outdated pdf -react <圖> -out <輸出>'`。

## 像素差（原型的技能頁；1200x800，任一色版差 >16 算不同；淺色 / 深色）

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

- **視覺 1:1**：各頁都移植了，多數場景像素差在 0.4–6%，剩下的主要是文字引擎差異與下面列的刻意差異。各頁的並排圖在
  `.agent-work/go-rewrite/ui-shots/<票>/`，沒有逐張人工看完。
- **繁中輸入法**：MyGo 原始碼有 macOS（NSTextInputClient）與 Windows（WM_IME）實作。無頭測試確認組字中的
  注音不會拿去搜尋、送出後才過濾。**沒用真的注音輸入法打過**，候選窗位置未知。上線前要人試打。
- **Windows**：平台層、中文字型與元件庫在 CI 的 windows-latest 實跑通過（見 `ci/WINDOWS.md`）。中文輸入法、
  實機 HiDPI、滑鼠點系統匣圖示仍未知。
- **長清單**：500 個技能只建立畫面上的 15 列；捲 200 次的版面計算約 10 ms（無頭，不含繪製）。
  真視窗的幀率沒量。列高不固定，捲軸長度是 MyGo 估的。SKILL.md 內文是單一文字元件，超大檔未測。
- **大小**（含內建的 Go 伺服器，`CGO_ENABLED=0`，MyGo 不需要 cgo；`-s -w` 是括號內）：macOS arm64 49.2 MB（34.4），
  Windows amd64 52.9 MB（37.6）、arm64 48.6 MB（34.2）。沒跟 Tauri 版比。
- **啟動與記憶體**（Mac mini，.app 用 `open` 開、50 個技能、`perftour.go`）：`open` 到技能清單出現約 0.94 秒（程序啟動後
  0.46 秒）。`footprint` 在技能頁 134 MB；每頁走一遍為一輪，20 輪在 140-147 MB，不成長。歡迎頁開著影片時到過 205 MB。
  歡迎影片另量過一次（真視窗、暫存 HOME、`-no-keyring`）：播放中 138 MB；視窗隱藏後播放器還在 70 MB（MyGo 已停止解碼，
  也還回繪圖記憶體），再釋放播放器 66 MB，重新顯示並重開 139 MB。視窗看不到時（含被整個蓋住）現在會釋放播放器，
  代價是回來從頭播、全螢幕會退出；只省約 4 MB。關掉對話框時本來就關閉播放器，沒另外量。
  重量：`go build -tags perftour`，用法在檔頭。
- **框架**：beta 版，API 仍可能變動；需要 Go 1.27.3。

## 平台層（`internal/platform`，對照 `src-tauri/src/lib.rs` 與 `src/lib/menu.ts`）

移植了：macOS 應用程式選單與快捷鍵；Windows 系統匣（顯示／退出，跟系統語言；右鍵開選單、左鍵雙擊開回）、關閉隱藏、
最小化進系統匣；單一實例；`aghub://`（Windows／Linux 每次啟動登錄）；Windows 開機啟動到系統匣；視窗大小位置還原；
淺深色跟隨系統（MyGo 內建）。

開發版的識別是 `aghub-go-dev`（資料夾、單一實例、Run 登錄值），`ci/release` 打包時換成正式版的。**scheme 仍是 `aghub`**：在裝了 Tauri
版的 Windows 上跑開發版會接走深層連結，下次開 Tauri 版才搶回去。Windows 的行為由 `go-desktop.yml` 用真的 exe 驗
（`ci/windows-smoke.ps1`）。macOS 只開窗一次：系統語言的選單列、第二個實例直接結束、SIGTERM 正常退出。

MyGo 沒有的，與因此和現在不同的地方：

- 首次開窗不會收進工作區（只收還原的視窗），150% 的 1080 列螢幕會蓋住工作列：Windows 上 `platform.Attach` 自己縮。
- 系統匣沒有雙擊事件：500 毫秒內兩次左鍵單擊算雙擊，不讀使用者的雙擊速度。
- 分不出最小化是按鈕還是 Win+D／Win+M／工作列：Windows 上全部收進系統匣（Tauri 版只有自繪的最小化鈕會）。
- macOS 的深層連結靠 .app 的宣告，`go build` 的執行檔收不到。打包設定在 `ci/macos/mygo.json`，指令見 `go-desktop.yml`；產出的
  `Info.plist` 有 `aghub`。開啟 .app 就會登錄 scheme；正式識別碼的版本在 CI 實際點過連結（見「從 Tauri 版更新」）。
- 開機啟動不用 MyGo 的：它的 Run 登錄值以識別碼命名，更新、裝回舊版、解除安裝就各找到不同的項目。自己寫 Tauri 版的那一個（值名 `aghub`）；
  指到的 exe 不在了（MSI 版更新後換了位置）就改指自己。Tauri 版以系統管理員身分執行時會寫進 HKLM，那種沒處理：照樣自動啟動，但設定顯示關閉。
- Tauri 版沒有 window-state 外掛，不記視窗位置；原生版會記。

無效的深層連結開回視窗並跳錯誤 toast（冷啟動也是）。

有效的深層連結打開匯入對話框，log 只記種類（不含網址）。選單的關於／設定／探索技能／管理 MCP 會切到對應頁。開機啟動的開關在設定頁。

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

## 接線後的現況與還沒移植

整個 app 由 `internal/platform` 的 `TestEveryEntryShowsItsPage` 無頭走過每個側欄與選單項目。側欄、路由、各頁、建立與匯入面板、
歡迎頁與導覽（含設定頁的重播）、深層連結匯入都接好了。

API 伺服器在 app 裡面（`go/server`，隨機 port、只聽 loopback），不需要另外的 aghub-api；`-api <url>` 指向別的伺服器（開發用），
`-no-keyring` 完全不開系統鑰匙圈。起不來時整個視窗顯示原因與重試。macOS 從 Finder 開啟時先讀登入 shell 的 `PATH`，
才找得到 git、claude 與編輯器。app data root 是 `$AGHUB_DATA_DIR`，否則資料夾 `aghub`（和 CLI 同一個，不是 bundle id）。

`internal/e2e` 用內建伺服器、暫存的 HOME 無頭跑整個 app：技能新增／編輯／刪除／授權、git 匯入與更新、MCP、子代理、停用代理、
專案、缺 claude 與鑰匙圈時的訊息、所有頁面走五輪；每步對照磁碟與 Go CLI。

SSH 遠端連線用 `go/remote`（系統的 `ssh`；與 Rust 版的差異寫在 `go/README.md`），由 `platform.connectOverSSH` 接給連線頁與專案頁的
遠端資料夾選擇。遠端宣告支援時，`connections.Manager` 把這台鑰匙圈的 git token 掛在那條連線自己的 `api.Client.GitTokens` 上：掃描、
更新檢查、來源比對、套用、接受改名都帶 `X-Aghub-Git-Tokens`，本機與不支援的遠端沒有這個函式，所以送不出去。`-no-keyring` 不轉送。

頁面測試的資料：

- 各頁自己的測試用的是照 `crates/api` DTO 寫的 stub（`cmd/stubapi`），只有 `internal/e2e` 接內建伺服器。
  stub 描述同一台機器：每條路由只登記一次（再登記就 panic），各頁拿到同一份代理、技能與伺服器；要不同的回答只能靠請求內容分
  （`inProject`、`about`）。`Options.Page` 只決定 `Fail`／`Delay` 影響哪頁的路由。測試要別種機器或失敗時，自己在前面放
  `SubagentsNet`。接線票以前的 React 基準是各頁自己的資料，要比對請用現在的 stub 重拍。

## 定期 skill 檢查（`internal/platform/schedule.go`，對照 `commands/skill_check.rs`）

名稱、參數、時間與 Tauri 版相同（launchd `com.aghub.skillcheck`、工作排程器 `aghub-skillcheck`、systemd `aghub-skillcheck.timer`，每天
09:00 跑 `aghub-cli check skills --online -g --json --write-result <data root>/skill-check-last.json`），所以從 Tauri 版更新只有一份排程。
開發版（`aghub-go-dev`）用的也是這些名稱：在裝了正式版的機器上切開關，改的是同一個排程。

`aghub-cli` 照舊要另外安裝，App 不附（Tauri 版也沒有）；找不到時設定頁說明去哪下載。

實跑證據：

- Windows（`go-desktop-e2e.yml` 的 schedule suite，`ci/env/schedule.ps1`）：向真的工作排程器註冊、立刻執行、讀結果、移除；Tauri 版那樣註冊的工作顯示為開啟、
  跑得起來、關得掉，程式不見時用 PATH 上的修復；寫不出結果的執行顯示結束碼 1。用本次編的與已發佈的 v2.44.3 `aghub-cli` 各跑一次，路徑含中文、`&`、`%`、空白。
  runner 是系統管理員帳號，**一般使用者註冊沒實測**。
- macOS：**沒有向真的 launchd 註冊**。plist 寫到暫存目錄、用 `plutil` 檢查並逐一比對參數，launchctl 由測試代答；同樣的參數在暫存 HOME 用已安裝的
  `aghub-cli` 2.44.3 跑過。`last exit code = N` 的格式取自這台 `launchctl print` 的其他工作。
- Linux：只有代答的測試，沒碰真的 systemd。

沒修的：

- Windows 每天 09:00 會閃一個主控台視窗（工作以登入使用者身分跑主控台程式，Tauri 版相同）。要藏得改排程的指令（包一層 `conhost --headless`，拿不到結束碼）
  或改用需要額外權限的登入類型。
- 工作排程器會展開路徑裡的 `%名稱%`；單一個 `%` 不受影響。

## 刻意與 React 版不同

外觀照舊，React 版的毛病不搬過來。括號內是 React 的行為；測試名稱前面是套件，空白表示沒有逐一對應，不代表沒有測試。

| 頁              | 原生版（React）                                                                                                              | 測試                                                                                          |
| --------------- | ---------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------- |
| 技能            | 自動檢查不開對話框：頁面橫幅列出連不到的來源，按了才逐個匯入 ZIP（只有 CLI 的 `--archive`）                                  | `app.TestUnreachedSourcesAreABannerNotAQuestion`                                              |
| 技能            | 沒帶 token 掃不到時說來源不存在或是私有的（一律叫人檢查 token）                                                              | `skillimport.TestScanHintWithoutAToken`                                                       |
| 外掛            | 「全部重新整理」被擋時逐個市集提供 ZIP（只報失敗）                                                                           | `plugins.TestRefreshAllOffersEveryBlockedSourceItsZIP`                                        |
| 外框            | Windows、Linux 用 Ctrl+, 開設定（只認 Cmd+,）                                                                                | `app.TestShortcutOpensSettings`                                                               |
| 外框            | 連 API 失敗、偏好檔讀不了或搬移失敗：顯示錯誤卡，不用預設值蓋掉                                                              |                                                                                               |
| 外框            | 歡迎頁影片在這台機器放不了：顯示一行說明（黑框）                                                                             | onboarding 測試                                                                               |
| 外框            | 深層連結匯入的 log 只記種類，不記網址（MCP 連結可能帶密鑰）                                                                  |                                                                                               |
| 外框            | 摺疊區標題用鍵盤聚焦時一定有焦點框（安靜版摺疊沒有）                                                                         | `kit.TestTitlesShowTheFocusRing`                                                              |
| 技能            | 空清單主按鈕是翻譯好的「探索技能」（顯示原始鍵名）                                                                           | `app.TestEmptyList`、`app.TestEveryKeyIsTranslated`                                           |
| 技能            | 第一次就讀不到：整頁錯誤卡與重試（顯示成空清單）                                                                             | `app.TestFailedListAndRetry`                                                                  |
| 技能            | 重讀或更新檢查失敗：保留內容，上方顯示原因與重試                                                                             | `app.TestFailedRefreshAndUpdateCheck`                                                         |
| 技能            | 清單未到只轉圈（宣稱沒有技能）                                                                                               | `app.TestLoading`                                                                             |
| 技能            | SKILL.md、檔案樹讀不到：原位置錯誤卡與重試                                                                                   | `app.TestFailedDetail`                                                                        |
| 技能            | 開資料夾、用編輯器開、開來源連結失敗：顯示原因                                                                               | `app.TestOpenFolderFailure`、`app.TestOpenURLFailure`、`api.TestOpenSaysWhyItFailed`          |
| 技能            | 刪除、批次刪除讀不到持有者：顯示原因與重試（沒有重試）                                                                       |                                                                                               |
| 技能            | 標籤對話框的關閉鈕顯示「關閉」（原始鍵名 close）                                                                             |                                                                                               |
| 技能            | 代理處理狀態的文字有翻譯（`processing`、`success`、`failed` 沒有翻譯）                                                       |                                                                                               |
| 技能            | 同步回 `success:false`：顯示失敗原因（回報成功）                                                                             | app.TestSyncRefused                                                                           |
| 技能            | 複製請求整個失敗：各列標成失敗並附原因（一直轉圈）                                                                           |                                                                                               |
| 技能            | 管理代理讀不到涵蓋資料：原因與重試（勾選框只是失效）                                                                         |                                                                                               |
| 技能            | 綁定憑證失敗附原因；憑證清單讀取失敗有重試，不當成沒有憑證                                                                   |                                                                                               |
| 技能            | 沒有編輯器時按鈕停用；開啟失敗、讀 SKILL.md／檔案樹失敗都顯示原因                                                            |                                                                                               |
| 技能            | 遷移預覽失敗、星號儲存失敗、標籤儲存失敗：顯示原因，輸入保留                                                                 |                                                                                               |
| 技能／外掛／MCP | 搜尋框有字時看得到、按得到清除鈕（React 的被欄位切掉）；skills.sh 照 React 不顯示                                            |                                                                                               |
| 設定            | 代理讀不到：整頁錯誤卡與重試（「沒有可用的代理」）                                                                           | `settings.TestAgentsThatCannotBeReadSayWhy`                                                   |
| 設定            | 代理開關儲存失敗：toast 附原因（沒有任何提示）                                                                               | `settings.TestAgentSwitchGoesBackWhenRefused`                                                 |
| 設定            | 憑證讀取中轉圈（只畫表頭）                                                                                                   | `settings.TestCredentialsBeingReadSpin`                                                       |
| 設定            | 沒有編輯器：停用的下拉「不可用」（空選單，未翻譯的 Select an item）                                                          | `settings.TestNoEditorsShowsAPlaceholder`                                                     |
| 設定            | 排程狀態讀不到：原因與重試（顯示成關閉、沒跑過）                                                                             | `settings.TestScheduleThatCannotBeReadSaysWhy`                                                |
| 設定            | 定期檢查指向的 aghub-cli 已不存在：說明不會執行，打開開關即修復（照樣顯示開啟）                                              | `settings.TestScheduleSaysWhatDoesNotRun`                                                     |
| 設定            | 找不到 aghub-cli 時，已註冊的排程仍可關閉（開關停用）                                                                        | `settings.TestScheduleSaysWhatDoesNotRun`                                                     |
| 設定            | 找不到 aghub-cli：說明去哪下載（只說要安裝）                                                                                 | `settings.TestScheduleSaysWhatDoesNotRun`                                                     |
| 設定            | 上次排程執行失敗顯示結束碼（沒寫出結果就只剩舊結果）                                                                         | `settings.TestRealSchedule`                                                                   |
| 設定            | 排程結果檔讀不到顯示原因（「尚未跑過背景檢查」）                                                                             | `settings.TestScheduleSaysWhatDoesNotRun`                                                     |
| 設定            | 重新註冊被 launchd 拒絕時保留原本的排程（刪掉 plist，排程就沒了）                                                            | `platform.TestFailedLaunchdRegistrationKeepsWhatWorked`                                       |
| 設定            | Windows：路徑長也能註冊（`schtasks /TR` 超過 261 字元就失敗）                                                                | `settings.TestRealSchedule`                                                                   |
| 設定            | Windows：用電池時也執行，09:00 沒開機就之後補跑（不執行、不補跑）                                                            | `platform.TestWindowsTask`                                                                    |
| 設定            | Windows：在工作排程器停用的工作顯示關閉（開啟）                                                                              | `platform.TestWindowsTask`                                                                    |
| 設定            | Linux：unit 裡的 `%`、`$`、`\` 有跳脫（systemd 會展開）                                                                      | `platform.TestSystemdTimer`                                                                   |
| 設定            | `AGHUB_DATA_DIR` 是相對路徑時，註冊絕對路徑（排程在別的目錄跑）                                                              |                                                                                               |
| 設定            | 日誌只清掉一部分：仍重讀清單與統計（只跳 toast）                                                                             | `settings.TestLogsClearedOnlyPartlySaySo`                                                     |
| 設定            | 日誌輪轉的無效值顯示範圍並擋下儲存（默默忽略輸入）                                                                           | `settings.TestLogRotationSettings`                                                            |
| 設定            | 編輯器偏好讀不到顯示錯誤，不當成沒設定                                                                                       |                                                                                               |
| 設定            | 定期檢查的 CLI 路徑重新註冊成功才儲存                                                                                        |                                                                                               |
| 設定            | 新增憑證失敗保留輸入，送出中不能重複送出                                                                                     |                                                                                               |
| 設定            | 離開設定頁再回來，更新下載狀態仍在，不會重複下載                                                                             | settings.TestUpdateIsCheckedDownloadedAndRestarted                                            |
| 覆蓋            | 技能或 MCP 讀不到：原因與重試（少掉那一區，都沒有就顯示空狀態）                                                              | `coverage.TestReadFailureAndRetry`、`coverage.TestServersFailureKeepsSkills`                  |
| 覆蓋            | MCP 讀到才畫表（先畫出缺 MCP 區段的表）                                                                                      | `coverage.TestWaitsForServers`                                                                |
| 覆蓋／skills.sh | 覆蓋頁的長搜尋字看得到游標（尾端被裁掉）                                                                                     |                                                                                               |
| skills.sh       | 搜尋失敗：原因與重試（「無結果」）                                                                                           | `skillssh.TestEmptyAndFailedSearch`                                                           |
| skills.sh       | 下一頁失敗：原因與重試（沒有提示）                                                                                           | `skillssh.TestNextPageFailure`                                                                |
| skills.sh       | 安裝 lock 讀不到：提示與重試（只是不標「已安裝」）                                                                           | `skillssh.TestLockFailure`                                                                    |
| skills.sh       | 安裝中關掉對話框：失敗用 toast 告知，舊結果不出現在下一個對話框                                                              | `skillssh.TestClosedWhilePending`                                                             |
| skills.sh       | 切到專案範圍後被隱藏的代理不送出（照送）                                                                                     | `skillssh.TestHiddenPickIsNotInstalledTo`                                                     |
| skills.sh       | 安裝請求失敗也重讀（只在成功時重讀）                                                                                         | `skillssh.TestInstallRequestFails`                                                            |
| skills.sh       | 等下一頁時仍可看完已取得的列（停在第 40 列）                                                                                 |                                                                                               |
| MCP             | 批次管理代理部分失敗：toast 帶第一個原因（沒有說明）                                                                         | `mcp.TestBulk`                                                                                |
| MCP             | 刪除、編輯部分失敗：列出每個代理的原因，編輯重試只送沒成功的（只報第一個）                                                   | `mcp.TestEveryRefusalIsNamed`、`mcp.TestEdit`                                                 |
| MCP             | 匯入部分失敗：說明成敗，只留失敗的代理重試（只報一個錯誤）                                                                   | `mcp.TestImport`                                                                              |
| MCP             | 匯入 JSON 的非整數逾時在前端報錯（送到伺服器）                                                                               | `mcp.TestImport`                                                                              |
| MCP             | 摺疊中的逾時欄位錯誤會展開「進階設定」（按鈕像沒反應）                                                                       | `mcp.TestCreate`                                                                              |
| MCP             | 另一種傳輸類型裡看不見的鍵值錯誤不擋送出                                                                                     | `mcp.TestHiddenPairsDoNotBlock`                                                               |
| MCP             | 剪貼簿匯入沒有可用內容：toast（沒反應）                                                                                      | `mcp.TestEnvFromClipboard`                                                                    |
| MCP             | 重新整理失敗：保留清單，顯示原因與重試                                                                                       | `mcp.TestStates`                                                                              |
| MCP             | 複製目的地讀不到：原因與重試（當成沒裝）                                                                                     | `mcp.TestTransfer`                                                                            |
| MCP             | 複製請求整個失敗：代理列顯示原因（一直轉圈）                                                                                 | `mcp.TestTransfer`                                                                            |
| MCP             | 代理列狀態圖示的無障礙文字有翻譯（讀出原始鍵名）                                                                             | `mcp.TestManageAgents`                                                                        |
| MCP             | 單筆刪除失敗後重讀清單；管理代理看不到的代理不讓「套用」可按、也不移除                                                       |                                                                                               |
| MCP             | 環境變數與 header 依鍵名排序（DTO 是 map，沒有順序）                                                                         |                                                                                               |
| MCP             | 複製目的地只在選定專案後讀取該專案；序列化失敗的 toast 附原因                                                                |                                                                                               |
| 外掛            | 詳情讀取中轉圈、失敗有原因與重試（空白）                                                                                     | `plugins.TestDetailBeingReadSpins`、`plugins.TestDetailFailureSaysWhy`                        |
| 外掛            | 清單、市集、來源重讀失敗：保留舊資料，顯示原因                                                                               | `plugins.TestRefresh`、`plugins.TestMarketFailsAndRetries`、`plugins.TestMarketplaceFailures` |
| 外掛            | 市集讀完前頁尾不顯示數量                                                                                                     | `plugins.TestMarketLoadingIsNotEmpty`                                                         |
| 外掛            | 編輯器清單讀不到：說明原因（只藏起按鈕）                                                                                     | `plugins.TestEditorsThatCannotBeReadSayWhy`                                                   |
| 外掛            | 啟停、複製失敗：顯示原因                                                                                                     | `plugins.TestToggleFailureSaysWhy`、`plugins.TestCopyServer`                                  |
| 外掛            | 更新成功顯示裝到的版本或「已是最新」（舊版號，可能出現 vv1.0.0）                                                             | `plugins.TestUpdate`、`plugins.TestUpdateWithNothingNewer`、`plugins.TestUpdatedTitle`        |
| 外掛            | 解除或重裝中途失敗後重讀                                                                                                     | `plugins.TestFailedUninstallReadsAgain`、`plugins.TestReinstallThatStopsHalfway`              |
| 外掛            | 本機市集資料夾不存在：顯示錯誤（沒反應）；列上按鈕的無障礙名稱帶名稱                                                         | `plugins.TestMarketplaceRows`                                                                 |
| 外掛            | 清單搜尋框的清除鈕看得到、按得到（被欄位切掉）                                                                               | `plugins.TestSearch`                                                                          |
| 子代理          | 建立時沒選代理：除紅框外顯示訊息（寫了但看不到）                                                                             | `subagents.TestCreate`                                                                        |
| 子代理          | 刪除失敗的 toast 附原因；刪除中對話框留著、不能取消                                                                          | `subagents.TestDeletePartly`、`subagents.TestDelete`                                          |
| 子代理          | 複製請求整個失敗：代理列顯示原因（一直轉圈）                                                                                 | `subagents.TestTransferRefused`                                                               |
| 子代理          | 搜尋無結果說「沒有符合的資源」（「尚無子代理」）                                                                             | `subagents.TestListAndDetail`                                                                 |
| 子代理          | 重讀失敗：保留清單，顯示原因與重試（沒有提示）                                                                               | `subagents.TestErrorAndRetry`                                                                 |
| 子代理          | 建立、編輯部分失敗：列出代理與原因，建立只重試失敗的（只報一個）                                                             | `subagents.TestCreatePartly`、`subagents.TestEditPartly`                                      |
| 子代理          | 取消或離開後才完成：toast 告知，不跳頁                                                                                       | `subagents.TestCreateCancelledThenFails`、`subagents.TestSavedAfterLeavingStays`              |
| 子代理          | 編輯中或顯示中的項目從清單消失：表單保留、詳情回未選取（右側空白）                                                           | `subagents.TestGoneWhileEditing`、`subagents.TestGoneWhileShown`                              |
| 子代理          | 複製目的地讀不到：原因與重試，停用「複製」（當成沒裝）                                                                       | `subagents.TestTransferDestinationUnread`                                                     |
| 子代理          | 建立、編輯按取消或離開後失敗：toast 告知                                                                                     |                                                                                               |
| 專案            | 清單、技能 lock 或代理讀取失敗、重讀失敗：指出哪一項、原因與重試，其餘照常可用（少掉那一段，或說沒有資源）                   |                                                                                               |
| 專案            | 專案清單讀不到顯示原因與重試（「找不到專案」）；只剩子代理在載入時顯示載入中（說沒有資源）                                   |                                                                                               |
| 專案            | 遷移預覽失敗：橫幅與對話框顯示原因與重試（沒有橫幅、對話框是空的）。對話框與技能頁是同一個，重試鈕在訊息下方（橫幅的在右側） |                                                                                               |
| 專案            | 本機新增專案沒選資料夾：顯示「請先選擇專案資料夾」（寫了但畫不出來）                                                         |                                                                                               |
| 專案            | 資料夾選擇器開啟失敗、專案存檔失敗：對話框內顯示原因（只寫 console）                                                         |                                                                                               |
| 專案            | 選另一類資源會清掉看不見的勾選（多選時重新出現，可能誤刪）                                                                   |                                                                                               |
| 專案            | 編輯伺服器時再點同一列，表單保留（關掉並丟失輸入）                                                                           |                                                                                               |
| 專案            | 批次刪除查不到持有者：顯示原因並停用刪除                                                                                     |                                                                                               |
| 專案            | 子代理的「編輯」按鈕可以用（按了沒反應）                                                                                     |                                                                                               |
| 推理            | 供應商清單、Agent 面板、preset、Agent 清單讀取失敗：原因與重試（空清單或只剩「官方」使用中）；重讀失敗保留舊資料             |                                                                                               |
| 推理            | 找同步目標失敗會顯示（沒有提示）                                                                                             |                                                                                               |
| 推理            | 儲存失敗捲到頂端讓錯誤看得到；重開對話框不留上次的錯誤與選擇                                                                 |                                                                                               |
| 推理            | 儲存中切走，完成後不把畫面拉回來；刪除失敗也重讀（伺服器可能做了一半）                                                       |                                                                                               |
| 推理            | 錯誤訊息引用到的 API key 遮成「••••」；顯示中的 key 不放進 tooltip                                                           |                                                                                               |
| 推理            | 寫死的英文 Show/Hide 無障礙名稱改用語系檔；官網連結只開 http(s)                                                              |                                                                                               |
| 技能、外掛      | 沒有路徑連得到來源：各路徑原因、開下載頁、匯入下載的 ZIP 接續原本的動作（只有 CLI 的 `--archive`）                           | `page.TestBlockedSourceOffersTheZIP`、`api.TestBlockedRequestsRunAgainFromTheChosenZIP`       |
| 技能、外掛      | 選過的 ZIP 只用在同一個來源的同一個分支，各分支分開問；要預設分支卻選到以別的分支命名的 ZIP 會拒絕（CLI 只警告）             | `e2e.TestAZIPServesOnlyItsOwnBranch`                                                          |
| 設定            | 「網路檢查」卡，複製的內容去掉帳密與使用者名稱（只有 `doctor --network`）                                                    | `settings.TestNetworkCheckShowsTheReportAndCopiesTheShareableOne`                             |
| 外框            | 文字放大到版面放不下時，頁面維持可讀寬度、水平捲動（沒跟 React 比）                                                          | `app.TestPagesStayReadableAtLargeTextSizes`                                                   |
| 技能            | Windows「用編輯器開啟」能啟動 PATH 上的 `.cmd`，如 VS Code 的 `code.cmd`（Rust 只啟動 `.exe`，回「program not found」）      | `go/internal/api` 的 `TestEditorScriptGetsThePathAsItIs`（Windows 才跑）                      |

錯誤原因照 `src/lib/api.ts`：API 有回訊息就顯示訊息，沒有才是 `Request failed with status code …` 加網址（假 API 的 500
沒標成 JSON，截圖裡是後者）。用量（`skills/usage`）讀不到仍不提示，同 React。

還不一樣、不是刻意的：

- 外掛清單搜尋沒照 Fuse 分數排序（`plugins/list.go`）。
- MCP、子代理等頁用 `kit.PendingButton`／`kit.AlertDialog` 的 `Pending`，送出中換成轉圈；推理頁照 React 保留文字。
- `kit.IconButton` 的 tooltip 靠左對齊按鈕（React 置中），重新整理鈕除外。
- 日誌輪轉的數字欄沒有瀏覽器的上下箭頭。
- 搜尋框清除鈕的無障礙名稱寫死英文 `Clear search`（`kit.go`）。
- 長錯誤 toast 的折行、長網址與指令的斷行位置、側欄長名稱（原生加「…」，React 直接裁掉）。
- 切換語言用 `unsafe` 原地換掉字串表（`page/language.go`），切換當下若有背景 goroutine 取字串會競態。

## 更新前的兩道保護（只有 Go 伺服器有，React 版沒有對應畫面）

使用者改過的技能（`SKILL_LOCALLY_EDITED`、`edited`）與可疑跡象（`SKILL_AUDIT_*`）都在視窗層的同一個對話框決定（`internal/page/guard.go`、`internal/kit/decision.go`），
安全的那個按鈕是預設焦點，Escape／關閉／點外面都等於它。文字全部是 App 自己的：伺服器的訊息帶 CLI 旗標，不顯示。

- 全部更新：其他照常更新，保留下來的用一則非紅色的常駐提示列出名稱，「挑選要覆蓋的」才開對話框。
- 可疑跡象：同一批的全部合在一個對話框問一次，同意後只重送看過的那幾個。
- `go/internal/api` 改了一處：`git/install` 有技能因內容被拒時保留掃描 session（裝到的是看過的內容，不是分支後來的），沒有任何代理要連結時也回報被拒的列。
- 自動的背景檢查只讀，不會開對話框。

限制與缺口：

- 改名（renamed）的列伺服器不給 `edited`，按下接受改名才知道。
- `apply-updates`、`apply-update`、`accept-rename`、`/skills/install` 同意後會重新抓來源；沒帶 `judgedCommit` 的（來源面板的更新、接受改名、skills.sh 與 deep link 安裝），
  上游剛好在這之間變了，裝到的內容可能和列出的不同。
- 從檔案匯入：同意後重讀資料夾，內容在這之間改了同上。
- 檢查跑不完（`SKILL_AUDIT_FAILED`）伺服器沒有附可翻譯的原因，只說「沒有跑完」。
- 加一條 audit 規則要在三種語言各加一句 `auditRule.<id>`，`logic.TestEveryAuditRuleHasText` 會擋。

## 疑似 Rust 問題

`POST skills/open`（`skills/edit` 同樣寫法）回傳 `Result<(), String>`，Rocket 對 `Err` 也回 200、原因放內文，React 版因此當成功。
2.44.3 實測：不存在的路徑回 200 與 `Failed to open folder: …`。原生版以「內文非空」判定失敗。

Go 版伺服器在 Windows 實機上測出、這個分支已修的兩個（Rust 版同樣寫法，沒在 Windows 實跑）：

- 沒設 `XDG_STATE_HOME`（一般使用者都沒設）時，全域的 MCP 與子代理寫入全部失敗（畫面顯示 Request timed out，log 是
  `skill mutation lock held, 'sub-agent write' gave up`）：全域鎖與 `Project(home)` 是同一個檔案的兩種寫法（後者有
  `\\?\` 前綴），被鎖了兩次。用解析後的路徑當 key（`go/internal/skill/lock/guard.go`，同 `go-cli` 的 `f2d3373f`）。
  `crates/skill/src/lock/guard.rs` 是同樣的寫法。
- 設定檔被別的程式開著時，訊息沒說是哪個檔。Go 版只在 sharing／lock violation 時帶上路徑
  （`go/internal/format/store.go`），其他 I/O 錯誤照 Rust 原文。

Windows 實機另外看到一個，Go 版伺服器已改（上面的差異表）：

- `open-with-editor` 在 Windows 只啟動 `<指令>.exe`，PATH 上的 VS Code 是 `code.cmd`，按「用編輯器開啟」得到
  `Failed to open editor: program not found`（編輯器清單卻顯示已安裝）。Rust 版仍是這樣（Tauri 版還當成功）。

Go 版伺服器照 Rust 行為、app 裡看得到的兩個：

- 沒有 claude CLI 時 `GET /plugins` 回 500「Failed to initialize plugin manager」，原因只進 log。原生版另外問
  `plugins/cli/status`，把原因顯示在錯誤畫面上（React 版只有一般的錯誤畫面）。
- 鑰匙圈不可用時，公開來源的更新檢查也回 `uncheckable`。

以下只讀過原始碼、沒有實跑：

- `read_log_stats`（`commands/logging.rs`）只要一行有兩個空白就算一筆日誌，不是日誌格式的行也算進級別統計。
- `add_marketplace` 與 `plugin_error`（`routes/plugins.rs`）只把原因寫進 log，回應只有「Failed to …」，使用者看不到原因。
- `POST /plugins/marketplaces/<name>/update` 一律更新全部市集；註解說 Claude CLI 不收名稱，但 `marketplace_update`
  本來就收 `Option<&str>`（沒有驗證 CLI 本身）。
- `PUT sub-agents/{name}` 改名後回傳舊的 `source_path`。
- 刪除推理供應商時伺服器先移除 Agent 的引用再刪供應商，中途失敗可能只做一半。

## Windows 實機測出的 MyGo 缺陷（可回報上游，尚未回報）

- **組字中移開焦點**：微軟拼音打 nihao、不選字就點別的欄位，欄位留下 `ni'hao`；Windows 原生文字框留下轉換後的字
  （實測 `你号`）。現在的 Tauri 版（Edge 引擎）同樣留下 `ni'hao`，所以和今天一樣、和原生控制項不一樣。注音三邊都是 `你好`。
  `ui` 的 `textEdit.blur()` 直接把 preedit 原文送出，app 的回呼拿到焦點變化時已經太晚，沒有幾行能繞的做法。
  最小程式 `ci/upstream/imeblur`（`go test` 不需要輸入法就看得到）。實機比對在 `ci/env/ime.ps1`。
- **Windows 11 ARM64 原生版的元素座標全是 0**：UI Automation 讀到的視窗矩形正確，裡面每個元素是 0,0,0,0，
  螢幕閱讀器的框與放大鏡跟隨因此失效；同一台跑 x64 版（模擬）正常。最小程式 `ci/upstream/arm64rect`（一顆按鈕：
  arm64 版 0x0，amd64 版 384x32，CI 的 a11y arm job 每次讀一次）。原因沒查出來（`get_BoundingRectangle` 在
  callback 裡寫的值是對的）。打包時可考慮在 ARM 上出 x64 版。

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

## macOS 桌面實跑（`scripts/macos-e2e.sh`）

只放真視窗才看得到的事；頁面行為在 `internal/e2e`。打包成自己的 bundle id `com.akrc.aghub.go-e2e`（不宣告 URL scheme，跑完
`lsregister -u` 並刪掉），內建伺服器、`-no-keyring`、每個情境一個暫存 HOME。需要登入中的桌面、輔助使用與螢幕錄製權限、
`swiftc`、已啟用的注音輸入法。執行中會搶前景並送按鍵；別的 app 一到最前面就整個停止（`STOP`），這條沒有實際觸發過。

2026-12-25 在 Mac mini（2x）整套跑兩次：第二次 14 ok、1 OPEN。涵蓋：launchd 的最小 PATH 下用登入 shell 找到 claude、選單與
快捷鍵、剪貼簿、原生資料夾與存檔面板、Cmd+W（直接結束程式）與 Cmd+Q、拖曳／最小尺寸／記位置、第二次啟動、VoiceOver 名稱
（無障礙樹）、注音組字、寫入中 `kill -9`、歡迎影片與 20 輪換頁記憶體、深淺色、1x、睡眠喚醒（後三項由
`scripts/macos-sysevents.m` 模擬，沒有動系統設定）。macOS 沒有系統匣與開機啟動（Tauri 版也只有 Windows 有），沒得測。
深層連結的系統派送沒測：測試用的 bundle 不宣告 `aghub`。

記憶體（`footprint`，兩次）：歡迎影片播放中 136–137 MB，關閉後 71–73 MB；換頁 1 輪 97–100 MB，5–20 輪 80–82 MB。

**`kill -9` 寫入中（已修 `../go`）**：原本直接複製進 `~/.aghub/<名稱>`，中斷後留下沒有 `SKILL.md` 的半份 Master，之後
每次匯入都回 `does not parse`。現在先複製到 store 裡的 `.aghub-stage-*` 再 rename；中斷只留下不列出的暫存資料夾（不自動清）。
修完只重跑 `kill-during-write`（通過）。`crates/core` 照讀碼仍直接寫進 Master，沒實跑也沒改。

## 從 Tauri 版更新（`internal/updater`、`ci/release`、`ci/upgrade`）

`go-desktop-upgrade.yml` 在 macOS arm64 與 Windows x64 實跑：用 `crates/desktop` 建 2.44.3（另加測試金鑰與本機更新網址），照使用者的方式安裝、設定主題
語言收藏標籤專案，按「檢查更新」換成 Go 版 2.45.0，再由 Go 版更新到 2.45.1，最後裝回舊版。Windows 另跑從 MSI 更新與解除安裝。

### Tauri 更新器（plugin-updater 2.14.1）要求什麼

- `latest.json`：先找 `darwin-aarch64-app`／`windows-x86_64-nsis`／`windows-x86_64-msi`，再找不帶後綴的。現在的 `windows-x86_64` 是 MSI；Go 版沒有
  MSI，三個 Windows 鍵都指到 setup.exe（更新器看檔頭 `MZ` 決定怎麼跑，不看鍵名）。
- 簽章是 minisign 預雜湊（`ED`）文字檔再 base64；trusted comment 裡的 `version:` 要等於公告的版本。所以簽章時一定要帶 `--app-version`。
- macOS：`.app.tar.gz`，最上層一個資料夾（名稱不拘），整包換掉現在的 .app。沒有權限就跳管理員密碼。
- Windows：以 `/P /UPDATE /R /ARGS …` 執行安裝程式，自己立刻結束。`installer.nsi` 沿用 Tauri NSIS 的位置（`%LOCALAPPDATA%\aghub`）、
  `HKCU\Software\akrc\aghub`、解除安裝鍵 `aghub`、捷徑與 AppUserModelID，所以只留一份、雙向都能覆蓋。MyGo 自己的安裝程式用別的位置，不能用。
- MSI 裝的（Program Files，所有使用者）：Go 的安裝程式先移除它（會跳 UAC，和現在每次更新一樣），再裝到使用者自己的資料夾。同一台的其他使用者要各自安裝。

### Go 版的更新器

MyGo 的更新器有自己的清單與簽章格式，不能共用同一份 `latest.json`，所以另寫。公鑰與網址由 `ci/release` 從 `tauri.conf.json` 讀出來編進去，只有一個來源；
`go build` 的開發版沒有，按鈕停用。和 Tauri 版不同：

- 簽章沒有 `version:` 就拒絕（Tauri 版接受）；下載寫進暫存檔，不整包放記憶體。
- 免安裝版不提供更新：安裝程式會多裝一份。
- macOS 更新後，換下來的 .app 留到下次啟動才刪。立刻刪（Tauri 版的做法）會讓系統查不到執行中的 App 是誰，到重開前 VoiceOver 等輔助使用程式讀不到視窗。
- proxy 位址由 MyGo 的 `netproxy` 選（環境變數、系統設定、PAC），連線走 `../go/server` 的 `ThroughProxy`，和內建伺服器同一套：407 重試一次；Windows 上要
  NTLM／Kerberos 登入的 proxy 用登入中的使用者登入（Tauri 版過不了）。`ci/upgrade/proxy.ps1` 在 CI 經這種 proxy 下載並驗證真的發布檔。

### 發布

`go run ./ci/release -version "$TAG" -out dist`，說明在檔頭。沒有金鑰就不簽、不產生 `latest-<系統>.json`。Go 1.27.3 要真的裝在機器上
（`setup-go`）：`go build -overlay` 不接受 GOTOOLCHAIN 下載在 module cache 裡的。

整組檔案（含 CLI、API、Linux 與合併的 `latest.json`）由 `go-release.yml` 產生並驗證，見 `ci/release/README.md`。不算排隊約 11 分鐘；
2.44.3 的舊 App 不在快取裡時（`crates/**` 或 `Cargo.lock` 改過，或快取被清掉）要先編，Windows 那格會到 25 分鐘以上。

| 檔案           | v2.44.3 | Go 版   |
| -------------- | ------- | ------- |
| `.dmg`         | 31.0 MB | 10.5 MB |
| `.app.tar.gz`  | 31.0 MB | 13.8 MB |
| `setup.exe`    | 19.6 MB | 11.1 MB |
| `.msi`         | 29.1 MB | 沒有    |
| `portable.zip` | 沒有    | 15.1 MB |

### 上線前要決定或處理

切換步驟、每種安裝方式的人會怎樣，在 `ci/release/README.md`。

- **macOS 12 以下**：Go 1.27 最低 macOS 13，Tauri 版是 10.13，`latest.json` 沒有最低系統版本的欄位，那些機器會更新成打不開的 App。選項：接受並公告；或先發一版
  Tauri 橋接版，在舊系統上不再檢查更新，隔一段時間才公告 Go 版。
- **Linux**：能建能開（GTK 4.14 以上），`.deb`、`.rpm`、AppImage 都有，`latest.json` 的 Linux 鍵留著讓 2.44.3 換過來。缺兩件：Go 版的更新器不支援 Linux，
  換過去之後要手動更新；AppImage 在沒有 GTK 4.14 的系統上換完就打不開（`.deb`、`.rpm` 則是拒絕安裝、舊版留著）。
- **Linux 的記錄檔路徑錯了**：`platform.go` 用 `LOCALAPPDATA`，在 Linux 是空的，所以寫到目前資料夾底下的 `com.akrc.aghub/logs`，那裡沒有這個資料夾就只印到
  stdout。Tauri 版是 `~/.local/share/com.akrc.aghub/logs`。沒修。
- `.deb` 的 GTK 要寫成 `Pre-Depends`：只寫 `Depends` 時，2.44.3 的更新器跑 `dpkg -i` 會先換掉檔案才發現缺 GTK，留下打不開的 App。MyGo 沒有這個欄位，
  `mygo.json` 借 `depends` 帶一個換行塞進去；升級 MyGo 時用 `dpkg-deb -I` 確認還在。
- `scripts/verify-release.sh` 要求 MSI 存在，換版時要改。
- **正式簽章與公證沒跑過**（票裡不能用密鑰）。步驟寫在 `ci/release/apple.sh`；憑證進鑰匙圈到 `codesign` 那段在 CI 用自簽憑證試過，公證那段沒有。要用同一個 Developer ID（team `37HFR5V2JJ`）與識別碼 `com.akrc.aghub`：鑰匙圈項目的存取權綁簽章身分，相同就照舊讀得到
  provider 金鑰；臨時簽章每次更新都會變，會跳出要求允許的視窗。這是推論，CI 的 macOS 沒有碰鑰匙圈。
- Go 版不再附 `aghub-api` 執行檔，伺服器在 App 裡。dmg 用 MyGo 的版面，不是 Tauri 版的背景圖。

### 裝回舊版

兩個系統都能啟動，主題、語言、收藏、標籤、專案都在（Windows 連 provider 金鑰）。舊版讀自己 webview 裡的主題與語言，所以是**更新前**的值，在 Go 版改的不會帶回去；
其餘在共用的 `store.json`。之後再更新到 Go 版，用的是 `store.json` 裡已搬過的主題與語言。
