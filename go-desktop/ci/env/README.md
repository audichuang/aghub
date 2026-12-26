# 桌面 App 的 Windows 實機測試

workflow 是 `.github/workflows/go-desktop-e2e.yml`（push main、對 main 的 PR、手動）：build job 編一次 amd64 與 arm64，每個 suite × 映像一個 job，截圖與記錄存成 artifact `go-desktop-e2e-<suite>-<映像>`，保留 14 天。
App 跑內建的 Go server，資料是腳本在 runner 的家目錄裡現種的（`lib.ps1` 的 `SeedHome`）。
`ci/windows-smoke.ps1`（在 `go-desktop.yml` 裡，同樣用 `lib.ps1`）另外管系統匣、aghub://、開機啟動的命令列與視窗狀態。

只能在用完即丟的機器上跑：腳本會清掉家目錄的 `.aghub`、`.claude`、`.agents`、`.codex`、`.claude.json`，改解析度、縮放、高對比、安裝語言、建使用者帳號、解除安裝 WebView2、重啟 Explorer。`SeedHome` 沒有 `GITHUB_ACTIONS` 就拒絕執行。

| suite     | 內容                                                                                                                                                                           | 映像                         |
| --------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------------------- |
| flows     | 技能新增／授權／撤銷／編輯器／刪除、git 更新與匯入、MCP 與子代理新增／修改／刪除、設定檔被別的程式開著、主題與開機啟動、同時啟動兩次、內建 server 的連線被切斷、巡覽後的記憶體 | windows-2025                 |
| a11y      | 每頁與對話框的名稱、角色、可呼叫、Tab 巡覽、焦點可見、Esc 與焦點歸位、高對比、文字大小 200%                                                                                    | windows-2025、windows-11-arm |
| ime       | 微軟注音與拼音的真實按鍵                                                                                                                                                       | windows-2025                 |
| locale    | 不帶 `-lang` 的繁中系統、中文路徑的存檔對話框                                                                                                                                  | windows-2025                 |
| display   | 縮放、解析度、存檔位置在螢幕外、拖曳與 Win+方向鍵                                                                                                                              | windows-2025                 |
| schedule  | 定期 skill 檢查向真的工作排程器註冊、立刻執行、讀結果、移除；舊 Tauri 版留下的工作；失敗的執行看得到（用這裡編的與已發佈的 aghub-cli）                                         | windows-2025                 |
| lifecycle | 標準使用者與唯讀資料夾、登出訊息、睡眠喚醒、Explorer 重啟、當掉後重開                                                                                                          | windows-2025、windows-11-arm |

沒涵蓋：windows-2022、200% 縮放、第二顯示器、真的登出與關機、skills.sh 與外掛的對話框。

## 加一個頁面或對話框

無障礙掃描：在 `a11y.ps1` 的 `$pages` 加一列 `@{ id = …; nav = <側欄的字串 key>; tab = <設定分頁 key> }`，或在 `$dialogs` 加一列 `@{ id = …; nav = …; open = <開啟按鈕的字串 key> }`；`select` 先點一個清單項目，`alert = $true` 表示 Esc 不該關掉它。
其他 suite 直接加一段 `Scenario '名稱' { … }`，共用函式在 `lib.ps1`。
