# Windows 實跑結果

來源：`.github/workflows/go-desktop.yml`，windows-latest（Server 2025 10.0.26100、en-US、Hyper-V 顯示卡、1920x1080）。
資料是 `cmd/stubapi` 的錄製 JSON，**沒有接真的 aghub-api**。同一個 workflow 的 macos-latest 跑格式、vet、測試、
編譯，並檢查打包出的 `Info.plist` 有 `aghub`。
artifact `go-desktop-windows`（留 14 天）：`smoke.txt`（逐項 ok／FAIL）、`probe.txt`（字型）、各次啟動的 stderr、螢幕截圖、
`headless-100`／`headless-150`（頁面無頭渲染）、`kit/`（元件庫淺深色無頭渲染）。

## 真的 exe 上驗過（`windows-smoke.ps1`）

| 項目       | 看到的                                                                                             |
| ---------- | -------------------------------------------------------------------------------------------------- |
| 關閉       | 自繪關閉鈕與 `WM_CLOSE`：視窗隱藏、程序仍在                                                        |
| 最小化     | 自繪鈕與 `SC_MINIMIZE`：視窗隱藏；UI Automation 讀工作列，`aghub - 1 running window` 消失          |
| 第二個實例 | 結束碼 0，原視窗回來且在最前面                                                                     |
| `aghub://` | 寫在 `HKCU\Software\Classes`；開連結送到執行中的 app；沒在跑時由 shell 啟動，連結寫進記錄檔        |
| 無效連結   | 開回視窗並跳 toast                                                                                 |
| 開機啟動   | `-autostart on/off` 改 Run 值；Tauri 版的 `aghub` 項目移除（別處安裝的保留、工作管理員關掉的不開） |
| 啟動參數   | `--mygo-opened-at-login` 與 `--minimized` 啟動時只在系統匣                                         |
| 視窗還原   | 最小化進系統匣後退出，下次回到同一位置大小；最大化經系統匣與重啟都保持                             |
| 系統匣退出 | 程序結束、結束碼 0                                                                                 |
| 主題與語言 | 沿用 Tauri 版 `store.json` 的深色與繁中                                                            |
| 畫面       | 100% 頁面 1200x800；150% 首次開窗 1805x999，在 1920x1008 工作區內；搜尋框打 `doc`、`技能` 有過濾   |
| 中文字型   | 不帶 `-lang` 與 `-lang zh-Hant` 的搜尋框打 `直骨，。`，截圖 0 像素差                               |

視窗約 0.2 秒出現，工作集約 60-90 MB（每輪 runner 略有不同）。

## 字型

- 沒指定語言的中文，不處理時是日文字型（`ja-JP`，Yu Gothic UI）；經 `platform.TagChinese` 後畫得和 `zh-Hant` 一樣。
- workflow 另編一個拿掉 `TagChinese` 的 `aghub-untagged.exe`，同一張截圖差 308 像素，證明真 exe 的字型檢查會失敗。
- `zh-Hant` 是 Microsoft JhengHei、`zh-Hans` 是 Microsoft YaHei（逐字比對 0 像素差）。這項與 `TagChinese` 後等於
  `zh-Hant` 都由 `ci/probe` 檢查，不符 CI 就失敗。

## 這次在 runner 上發現的

- 150% 首次開窗高 1097px，蓋住工作列、超出 1080 列的螢幕（MyGo 只替還原的視窗收進工作區）。已修，smoke 每種縮放都
  檢查視窗不大於工作區。Tauri 版沒有自己收尺寸，是否一樣超出沒實測。
- 紅的兩項在測試：全選寫死 `Super+A`（Windows 要 `Ctrl+A`）、`TestURLScheme` 沒關記錄檔就刪暫存目錄。已修。
- 仍有的差異：標題列按鈕是 MyGo 內建樣子（寬 46 DIP，React 版 48px）；toast 是 MyGo 樣子，會蓋到下方按鈕。

## runner 看不到的

- 系統匣圖示能不能看到、滑鼠點不點得到：腳本是把通知區域會送的訊息直接貼給 MyGo 的視窗。
- 真的中文輸入法（組字、候選窗位置）：`SendKeys` 送的是組好的字。
- 繁中系統（沒有語言包）：系統匣選單只看過英文，介面語言只用 `-lang` 與存下的語言驗過。
- 真 GPU 的繪製與幀率、HiDPI 實機、多螢幕不同縮放（150% 是用未公開的系統參數切虛擬螢幕）。
- Windows 11 客戶端外觀（圓角、貼齊版面配置）、拖曳標題列、Win+D、登出與關機、螢幕閱讀器。
- 從真的 Tauri 安裝版原地升級（開機啟動項目是腳本自己寫的），以及以系統管理員身分寫進 HKLM 的項目（沒處理）。
- 接真 aghub-api 的行為。

## 端到端測試（`go-desktop-e2e.yml`、`ci/e2e/`）

真的 `aghub.exe` 對上這個 repo 建出的 `aghub-api`（Windows x64，在 arm64 上是模擬執行），用滑鼠與鍵盤操作：UI Automation 只用來找位置與讀畫面，
每一步之後比對畫面、磁碟（連結目標、lock、設定檔）與發行版 `aghub-cli` 2.44.3 的回報。每個情境一個全新的家目錄：Rust
不看 `USERPROFILE`，所以 `run.ps1` 改寫 runner 帳號的 `ProfileList\<SID>\ProfileImagePath`，跑完改回；它另外把測試憑證放進
`LocalMachine\Root`。因此只准在丟棄式的 CI runner 上跑。技能來源是 loopback 的 HTTPS git 伺服器（`e2e/gitserver`），
其他對外請求指向沒人聽的 proxy。

`AGHUB_E2E_API` 指到後端執行檔，之後換成 Go 伺服器只改這個值。

輸出（artifact `go-desktop-e2e-<os>-<shard>`，留 14 天）：每一步一張編號截圖、`e2e.txt`、app 與後端的 log；失敗的情境另有
`fail-<名稱>/`（截圖、UI Automation 樹、家目錄清單、app log、假 claude 的呼叫紀錄）。

### 加一個情境

在 `e2e/scenarios/*.ps1` 加一段，不用改別處：

```powershell
Scenario 'my-page-does-x' {
    New-Granted 'alpha-notes'                 # 先鋪磁碟
    Boot                                      # 起後端與 app
    Step 'what it does' {
        Press 'Skills' -Type Button           # 名稱寫英文，依本輪語言自動換
        Fill 'Search skills...' 'alpha'
        Expect 'alpha-notes'                  # 畫面
        Expect-File '.aghub/alpha-notes/SKILL.md' 'name: alpha-notes'
        Expect-Cli claude skills 'alpha-notes'
    }
}
```

要等 `Not ported yet` 的頁面接上才能跑的情境加 `-Wired`：它改用 `e2e/wiring/overlay.sh` 編出的 `aghub-wired.exe`
（只存在於 CI）。頁面接進 app 後 overlay 自己停用，情境不用改。

全域 MCP／子代理的寫入在真的 Windows 家目錄下會卡在自己的鎖上（見下），所以會寫這些檔的情境加 `-StateHome`
（設 `XDG_STATE_HOME`）；`mcp-global-write-real-home` 不加，專門看這個缺陷還在不在。一個情境打超過 1000 次後端要求也算失敗：
畫面照樣過得了檢查的無限重抓只看得到這裡。

### 已知產品缺陷（情境不因此失敗，job summary 另列）

清單以 job summary 的 `Product defects seen by this run` 為準。需要改 Rust 的：

- Windows 上全域 MCP／子代理的新增、修改、刪除一律逾時：`crates/skill/src/lock/guard.rs` 的 `MutationScope::lock_path`
  只有 Project 那支做 canonicalize，同一把鎖被同一個程序用兩個路徑鎖兩次。
- 寫入 Codex 的 MCP 會刪掉 `config.toml` 的所有註解（`crates/agents/src/format/toml_format.rs`）。

- 「在編輯器中編輯」對 PATH 上的 `code.cmd`（VS Code 的裝法）沒有任何反應：路由回 200、原因放在內文，這個 app 與
  React app 都丟掉（`crates/api/src/routes/integrations.rs`）。

- 另一個 aghub 程序正在寫同一個檔時，存檔偶爾回 `Access is denied. (os error 5)`：畫面有說、沒有資料遺失、重存成功。

app 本身的：正式 exe 收到 `aghub://` 匯入連結後沒有交給匯入對話框（`main.go`），該情境跑在 `aghub-wired.exe`；從 git
匯入完成後，標題的無障礙名稱仍是舊的（`internal/page/skillimport/git.go`）。

「開啟資料夾」只驗到 Explorer 被要求開 `...\.claude\skills\alpha-notes`：它跑在 runner 的真實帳號下，把換掉的家目錄
當成自己的，看不到內容。

### arm64

MyGo v1.0.0-beta.15 的原生 arm64 版在 UI Automation 回報空的元素座標，滑鼠沒有地方可點。`run.ps1` 開頭先開原生版檢查：
座標是空的就改用同一份原始碼編出的 amd64 版跑情境，並在 summary 寫明原生版只驗到能啟動、元素讀得到名稱。MyGo 修好後自動改回原生版。

記憶體：切 150 次頁面，x64 上 75 次後大致持平（2026-12-25 量到約 100 MB 升到 145 MB），檢查的是後 75 次不超過 20 MB。
