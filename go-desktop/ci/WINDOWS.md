# Windows 實跑結果

來源：`.github/workflows/go-desktop.yml`，windows-latest（Server 2025 10.0.26100、en-US、Hyper-V 顯示卡、1920x1080）。
資料是 `cmd/stubapi` 的錄製 JSON，**沒有接真的 aghub-api**。圖與 log 在該 run 的 artifact `go-desktop-windows`。

## 實際看到的

- 原生版在 Windows 跑得起來：視窗約 0.2 秒出現，8 秒後仍存活且有回應，工作集 67-84 MB。
- 100%（96 DPI）頁面 1200x800；150%（144 DPI）真視窗被收進工作區（1802x996 px），文字清晰、版面沒破。
- 淺色／深色跟隨系統的 `AppsUseLightTheme`。無頭渲染（100%、150%，淺深色，繁中）與真視窗一致。
- 鍵盤輸入 `doc`、`技能` 進搜尋框：清單有過濾，UI Automation 讀回的值相同。
- 視窗按鈕：最大化、還原、關閉都能按；按關閉鈕與 `WM_CLOSE` 的結束碼都是 0。

## 字型與標題列

- 繁中（`zh-Hant`）是 Microsoft JhengHei，簡中是 Microsoft YaHei（`ci/probe` 逐字比對，0 像素差）。
- 沒指定語言的文字（en-US 系統、英文介面裡的中文）是 **Yu Gothic UI**（日文字型）。修正：`internal/platform` 給這種文字標繁中（或使用者清單裡的中文），Windows 上待跑。
- 拉丁字是 MyGo 的 `system-ui`（Segoe UI），路徑用 `monospace`（Cascadia Mono／Consolas，沒確認是哪個）。
- 標題列是自繪的 32 DIP，左邊 `aghub`；右上最小化／最大化／關閉由 MyGo 畫成 Windows 11 樣式（寬 46 DIP）。
- 深色圖的關閉鈕呈紅色，是上一輪點擊後滑鼠停在上面（hover），不是缺陷。

## 缺陷

| 缺陷                                        | 原因                                                              | 狀態                     |
| ------------------------------------------- | ----------------------------------------------------------------- | ------------------------ |
| 沒帶 `-lang` 時介面一律英文（macOS 也是）   | 沒呼叫 `SetLanguages`，MyGo 的 `Locale()` 固定回 `en`             | 已修（`main.go`）        |
| Windows 頁面只有 1184x791                   | 視窗尺寸含邊框，Tauri 指的是內容區                                | 已修（`UseContentSize`） |
| 關閉就結束、最小化進工作列，也沒有系統匣    | Tauri 版 Windows 是關閉隱藏、最小化進系統匣（`src-tauri/lib.rs`） | 已移植，Windows 上待跑   |
| 打字時 log 警告整個右側面板重建             | `internal/app/panel.go` 的 `Dynamic` 同時讀搜尋字串               | 已修                     |
| 標題列按鈕寬度、圖示與 React 版不同（48px） | 用 MyGo 內建按鈕，React 版是自己的 `window-controls.tsx`          | 未做                     |
| 空清單按鈕顯示 `discoverSkills`             | React 版語系鍵寫錯，照抄                                          | 見 `FINDINGS.md`         |

## 系統匣、深層連結、開機啟動

`windows-smoke.ps1` 會驗：最小化／關閉收進系統匣、第二個實例、雙擊與選單開回、`aghub://` 登錄與開啟（執行中與冷啟動）、視窗位置
還原、Run 登錄值（含接手 Tauri 版的舊項目）與兩種開機參數、記錄檔、無效連結的 toast，以及存下的深色主題與語言。**寫好了，還沒在 runner 上跑過。** 系統匣圖示沒有可靠的方式用滑鼠點，腳本是把
通知區域會送的訊息直接貼給 MyGo 的視窗，所以「圖示看得到、滑鼠點得到」仍要人在實機確認。

## CI 看不到的

- 真的中文輸入法（注音／倉頡組字、候選窗位置）：`SendKeys` 送的是組好的字。
- 繁中系統：runner 沒有語言包，只驗過 `-lang zh-Hant`；跟隨系統語言只在 macOS 用 `ci/probe` 驗過。
- 真 GPU 的繪製與幀率；HiDPI 實機、多螢幕不同縮放（150% 是用未公開的系統參數切虛擬螢幕）。
- Windows 11 客戶端外觀（圓角、貼齊版面配置）、拖曳標題列、接真 aghub-api 的行為。
