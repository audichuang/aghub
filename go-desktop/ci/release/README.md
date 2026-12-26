# 發布 Go 版

現在發布的仍是 Rust 版（`release.yml`）。`go-release.yml` 只把一個 commit 變成發布需要的整組檔案並驗證，留在 workflow 的 artifact `release-assets`，
不建 tag、release 或 draft，也沒有那個權限。

| 步驟    | 做什麼                                                                                                                        |
| ------- | ----------------------------------------------------------------------------------------------------------------------------- |
| Build   | `main.go` 在各系統打包桌面版；`go/ci/build.sh`、`pack.sh` 交叉編譯 CLI 與 API。版本只來自 workflow 的 `VERSION`               |
| Sign    | `main.go -finish` 簽五個更新檔、寫唯一一份 `latest.json`、複製三個不帶版本的檔名。平常用當次產生、用完就丟的金鑰              |
| Check   | `check/` 看整組檔案：名稱、格式、CPU、版本、簽章、`latest.json`、大小。要 7-Zip 24.01 以上                                    |
| Start   | `smoke.sh` 在五種系統解開壓縮檔、啟動 CLI 與 API；Ubuntu 另把 2.44.3 的 `.deb` 換成新的，並開啟 `.deb` 與 AppImage 的視窗     |
| Upgrade | `go-desktop-upgrade.yml`：2.44.3 用自己的更新器換成這組檔案（macOS、Windows，Windows 含 MSI）。檔案會用測試金鑰重簽，內容不變 |

對真的 draft 或已發布的版本也能查（公鑰取自 `tauri.conf.json`）：

```bash
gh release download v2.45.0 -R audichuang/aghub -D /tmp/set
cd go-desktop && go run ./ci/release/check -version 2.45.0 -dir /tmp/set
```

## 切換步驟

1. 決定下面「刻意放棄的」可以接受，尤其 macOS 12 以下與舊 Linux 的 AppImage。
2. 手動執行 `go-release.yml`（要先在 `main`），勾 `real_signing`。這會用正式金鑰、Developer ID 與公證（`apple.sh`），仍不發布。**這條路從沒跑過**；綠了再下載
   dmg，在一台 Mac 上開一次，並確認已存的 provider 金鑰讀得到。
3. 改 `release.yml`：
    - `go-release.yml` 加 `workflow_call`（`version`、`real_signing`），`REAL` 的條件加上 tag 推送；checkout 要指定 tag。
    - `build-tauri`、`build-cli` 換成呼叫它（`secrets: inherit`），之後一個 job 下載 `release-assets`，用一次 `action-gh-release`（`draft: true`）全部上傳。
      不要再用 `tauri-action`：它會自己寫 `latest.json`。
    - `verify-ci` 現在只看 `ci.yml`；要一併要求 `go.yml` 與 `go-desktop.yml`，它們有路徑過濾，那個 commit 沒跑過就要手動跑。
4. 改 `scripts/verify-release.sh`：拿掉 MSI 那一項，並對下載的 draft 跑 `check/`。其他名稱與三個必要的鍵不變。
5. 改 `release.yml` 的 tap 步驟：`Formula/aghub-cli.rb` 的 `on_linux` 可加 `aghub-cli-aarch64-unknown-linux-gnu.tar.gz`；`Casks/aghub.rb` 加
   `depends_on macos: ">= :ventura"`，否則舊系統會裝到打不開的 App。檔名、`app "aghub.app"` 不變。
6. 同一個 PR 改 `.agents/skills/releasing-aghub`、README 的系統需求，並拿掉 `ci.yml` 替發布暖快取的 job。`crates/desktop/src-tauri/tauri.conf.json`
   要留著：公鑰、更新網址與圖示都從那裡讀。
7. 版本用 2.45.0 以上：遠端以 major.minor 判斷相容。先發 prerelease 看 draft，再發正式版。
8. 發布後在裝著 2.44.3 的 Mac 與 Windows 各按一次「檢查更新」。

**退回**：更新器不會降版。要撤回時發一個版本更高的 Rust 版；個別使用者可以直接裝回舊版（資料會留著，見 `go-desktop/FINDINGS.md`）。

## 已安裝 2.44.3 的人會怎樣

| 裝的是                                                                                                     | 切換時                                                                                                                                                     |
| ---------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `aghub_2.44.3_aarch64.dmg`、`aghub_mac_arm.dmg`                                                            | App 內更新，換掉同一個 `aghub.app`（抓 `aghub_aarch64.app.tar.gz`）。macOS 12 以下會換成打不開的 App                                                       |
| `brew install --cask audichuang/tap/aghub`                                                                 | 同上，或 `brew upgrade` 抓新的 dmg                                                                                                                         |
| `aghub_2.44.3_x64-setup.exe`、`aghub-windows-setup.exe`                                                    | App 內更新，裝在同一個位置                                                                                                                                 |
| `aghub_2.44.3_x64_en-US.msi`                                                                               | App 內更新抓到的是 setup.exe：跳一次 UAC 移除 MSI 版，改裝到目前使用者的資料夾。同一台的其他使用者要各自安裝；用群組原則派送 MSI 的要改派 setup.exe        |
| `aghub_2.44.3_amd64.deb`                                                                                   | App 內更新跑 `dpkg -i`。有 GTK 4.14（Ubuntu 24.04、Debian 13 起）就換好；沒有時 dpkg 拒絕、舊版原封不動，`apt install ./檔案` 會補上 GTK，太舊的系統補不了 |
| `aghub-2.44.3-1.x86_64.rpm`                                                                                | 同上，`rpm -U` 拒絕時用 `dnf install ./檔案`                                                                                                               |
| `aghub_2.44.3_amd64.AppImage`、`aghub-linux.AppImage`                                                      | App 內更新直接換掉檔案。**沒有 GTK 4.14 的系統，換完就打不開**，要自己抓回舊版                                                                             |
| `aghub-cli-aarch64-apple-darwin.tar.gz`、`-x86_64-unknown-linux-gnu.tar.gz`、`-x86_64-pc-windows-msvc.zip` | 沒有自動更新；同名的新檔，裡面一樣只有一個執行檔。多了 Linux arm64 與 Windows arm64                                                                        |
| `brew install audichuang/tap/aghub-cli`                                                                    | `brew upgrade`                                                                                                                                             |
| 遠端機器上的 `aghub-api`（桌面版裝的，或 `aghub-api-x86_64-unknown-linux-gnu.tar.gz`）                     | 新桌面版連上時說版本不符，按重新部署就換新。還沒更新的 2.44.3 桌面版照舊抓 v2.44.3 的 `.deb`，所以舊的 release 不能刪                                      |

Linux 使用者換到 Go 版之後，App 內更新就停了（Go 版的更新器只有 macOS 與 Windows），之後要手動下載或用套件管理。

## 刻意放棄的

- MSI、macOS 12 以下（Go 1.27 的下限）、沒有 GTK 4.14 的 Linux 桌面。
- Linux 的 App 內更新。`latest.json` 仍有 Linux 的四個鍵，讓 2.44.3 換得過來。不想讓舊系統的 AppImage 壞掉，就從 `main.go` 與 `check/` 拿掉
  `linux-x86_64`、`linux-x86_64-appimage`，`verify-release.sh` 也不能再要求它：那些人檢查更新會看到錯誤，但舊版還能用。
- 附在 App 裡的 `aghub-api` 執行檔（伺服器在 App 本身）、dmg 的背景圖。
