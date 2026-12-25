[English](./README.md) | 繁體中文

# mc-spec

**高頻、離線、查詢延遲低於 10 ms 的唯讀 Minecraft 全方位知識引擎（Go + 純 Go SQLite FTS5），提供 CLI 與 MCP 介面查詢協定封包、Registry、核心 API、清洗版 Wiki 機制與跨版本結構比對。**

`mc-spec` 是 `smile-minecraft` 四核心 AI Agent 自動化開發聯盟的唯讀知識層，與 [mc-dev-serve](https://github.com/smile-minecraft/mc-dev-serve)、[mc-asset](https://github.com/smile-minecraft/mc-asset) 及 [BloodCraft](https://github.com/smile-minecraft/BloodCraft) 透過 CLI 與 MCP 協作，消除跨版本開發時的 API 幻覺、過時呼叫與封包欄位錯誤。

> **專案狀態**：`v0.0.1-dev`。SQLite FTS5 查詢引擎、`core` / `wiki` / `docs` 知識包管線、CLI 與 MCP 伺服器均已實作，並由全離線測試套件涵蓋；`vanilla-src` 索引僅限本機私有。

## 核心架構特色

- **Go 單一靜態執行檔（`CGO_ENABLED=0`）**：編譯為零依賴原生執行檔，直接執行於 macOS / Linux / Windows 宿主機（無需 Docker），啟動與查詢皆低延遲。
- **純 Go SQLite FTS5（`modernc.org/sqlite`）**：採確定性 BM25 全文檢索，不依賴向量資料庫（Vector DB）、外部服務或 Embedding API Key；離線查詢 P95 延遲低於 10 ms，跨版本 `.db` 結構比對（`diff-version`）無需任何伺服器。
- **模組化離線知識包**（本機快取於 `~/.cache/mc-spec/`，可用 `--cache-dir` 或 `MC_SPEC_CACHE_DIR` 覆寫）：
  - **`core`（預設必裝）**：Mojang Data Generator `reports/`（blocks、registries、packets、commands、tags）、精確封包 Schema 與人工維護之核心約束規則庫（Folia 執行緒邊界、Paper API、1.20.5+ Data Components 遷移規則）。授權：MIT。權威層級：`primary`。
  - **`wiki`**：清洗版 `minecraft.wiki`（含原 `wiki.vg` 協定文件），自動剔除 Bedrock 專屬段落、Trivia、畫廊與冗長歷史紀錄，以「頁面 > 章節」細粒度建索引。授權：**CC BY-SA 3.0**，每筆結果皆附帶來源頁名、章節標題與授權標註。權威層級：`secondary`。
  - **`docs`**：Paper / Folia 官方文件與 Javadoc、Adventure / MiniMessage 文件、PumpkinMC Docs 與 Rustdoc JSON，保留 `Deprecated` 標記與替代建議。授權：MIT。權威層級：`secondary`。
  - **`vanilla-src`（嚴格本機私有）**：僅由開發者於本機執行 `mc-spec index-vanilla`，以 Vineflower + Mojang 官方 Mappings 建置於 `~/.cache/mc-spec/local-src/<version>.db`。**絕不入版控、絕不打包、絕不對外發布**；它是唯一沒有 MCP 索引工具、也沒有任何 release 產物的知識包。權威層級：`primary`。

## 防 Context 爆炸與權威層級設計

- **兩段式查詢（Summary First, Drill-down On Demand）**：搜尋類工具僅回傳 Top-K 精簡摘要（預設 10 筆，上限 100 筆），絕不回傳文件本文；鎖定目標後再由 drill-down 工具單筆讀取，單次上限 **120 行**（`--max-lines` 只能調降、絕不能突破上限）。
- **明確資料權威層級**：每筆回應皆附帶層級與授權——`primary`（`core` + 本機 `vanilla-src`）> `secondary`（`wiki` + `docs`）> `arbiter`（`mc-dev-serve` + `BloodCraft` 實機雙服差分）。

## CLI 指令面

所有指令皆支援 `--json`（輸出結構化 JSON；錯誤訊息以 JSON 物件寫入 stderr），否則輸出精簡人類可讀格式。結束碼：`0` 成功、`1` 執行錯誤、`2` 用法錯誤。

共用查詢旗標：`--json`、`--cache-dir DIR`、`--version VER`、`--limit N`、`--max-lines N`。

| CLI 指令 | MCP Tool | 指令專屬旗標 | 功能說明 |
| --- | --- | --- | --- |
| `mc-spec sync` | `spec_sync` | `--pack`、`--force`、`--base-url`、`--tag` | 自 GitHub Releases 下載並驗證 `core`、`wiki`、`docs` 知識包至本機快取；本機檔案 SHA-256 已相符時略過下載 |
| `mc-spec index-vanilla` | *（僅本機 CLI）* | `--version`（必填） | 於本機下載原版 `server.jar` 與 Mappings 並以 Vineflower 建立私有 FTS5 索引 |
| `mc-spec packet` | `spec_lookup_packet` | `--direction`、`--state` | 回傳精確封包 ID、方向（`c2s`/`s2c`）、欄位數與資料型別定義 |
| `mc-spec registry` | `spec_lookup_registry` | `--registry`、`--key`、`--protocol-id`、`--numeric-id` | 回傳 Registry ID、方塊狀態與預設屬性 |
| `mc-spec api` | `spec_lookup_api` / `spec_read_symbol` | `--module`、`--deprecated`、`--read`、`--offset` | 兩段式查詢 Paper / Folia / Adventure / MiniMessage / PumpkinMC API 簽章與 Deprecated 標記 |
| `mc-spec wiki` | `spec_search_wiki` / `spec_read_wiki_section` | `--page`、`--section` | 兩段式搜尋與精準讀取清洗版 `minecraft.wiki` 單一章節（CC BY-SA 3.0） |
| `mc-spec constraints` | `spec_check_constraints` | `--platform`、`--severity`、`--category` | 回傳目標核心與版本的執行緒安全與版本遷移必守規則 |
| `mc-spec diff-version` | `spec_diff_version` | `--from`、`--to`、`--topic` / `--topics`、`--from-path`、`--to-path` | 直接比對兩版 `.db`，列出新增、移除、變更與破壞性變更清單 |
| `mc-spec vanilla` | `spec_search_vanilla` | `--class`、`--method`、`--descriptor`、`--read`、`--start-line` | 檢索本機私有反編譯索引並精準讀取原版實作片段 |
| `mc-spec mcp` | *（stdio 傳輸）* | 共用查詢旗標 | 以 MCP（JSON-RPC 2.0 over stdio）提供查詢引擎 |
| `mc-spec version`、`mc-spec help` | — | — | 輸出版本或指令總覽 |

範例：

```bash
mc-spec sync --version 1.21
mc-spec packet --version 1.21 --json "add entity"
mc-spec api --json --limit 5 "sendMessage"
mc-spec api --json --read "sendMessage" --max-lines 40
mc-spec wiki --json "protocol"
mc-spec constraints --platform folia --severity error
mc-spec diff-version --from 1.20.4 --to 1.21 --topic packets,registries
```

## MCP 工具面

`mc-spec mcp` 以 JSON-RPC 2.0 over stdio 恰好提供 10 個工具，回應格式、權威層級與 120 行 drill-down 預算皆與 CLI 一致：

| MCP Tool | 階段 | 功能 |
| --- | --- | --- |
| `spec_sync` | — | 自 GitHub Releases 下載並驗證 `core`、`wiki`、`docs` 知識包 |
| `spec_lookup_packet` | 第一段 | 以封包數字 ID、精確名稱或關鍵字回傳 Top-K 封包摘要 |
| `spec_lookup_registry` | 第一段 | 以 Registry 類型、key、protocol id、numeric id 或關鍵字回傳 Top-K 條目摘要 |
| `spec_lookup_api` | 第一段 | 回傳 Top-K 文件摘要（簽章、模組、Deprecated、替代方案），不含本文 |
| `spec_read_symbol` | 第二段 | 以 id、簽章或名稱讀取單一符號文件，上限 120 行 |
| `spec_search_wiki` | 第一段 | 回傳 Top-K Wiki 章節摘要，附來源頁名、章節標題與 CC BY-SA 3.0 標註 |
| `spec_read_wiki_section` | 第二段 | 讀取單一清洗版「頁面 > 章節」區塊，上限 120 行，必附授權標註 |
| `spec_check_constraints` | 第一段 | 依平台、嚴重度、分類或關鍵字查詢核心約束規則 |
| `spec_diff_version` | 第一段 | 比對本機快取中兩份 core 知識包（封包、Registry、API 符號） |
| `spec_search_vanilla` | 第一段／第二段 | 檢索嚴格本機私有的反編譯索引，並可讀取單一受限片段 |

`index-vanilla` 刻意不出現在 MCP 工具面：它會下載並反編譯大型產物，僅保留為本機 CLI 指令。

## 知識包 Release 發布管線

知識包由 [.github/workflows/packs-release.yml](./.github/workflows/packs-release.yml)
以 GitHub Releases 發布（每週排程與 `workflow_dispatch` 手動觸發）：產出
`core-<version>.db.gz`、`wiki-<version>.db.gz`、`docs-<version>.db.gz`、
每個產物對應的 `sha256sum` 相容 `.sha256` 檔與 `manifest.json`。
`scripts/check-release-artifacts.sh` 會嚴格檢查發布目錄，拒絕任何其他檔案——任何
`vanilla-src`、`local-src` 或反編譯 `.java` 產物都不可能進入 release。完整管線說明見
[docs/packs-release.md](./docs/packs-release.md)。

## 生態系成員

- **[mc-dev-serve](https://github.com/smile-minecraft/mc-dev-serve)**：單容器多測試服 Docker 沙盒、CLI 與 MCP 控制面。
- **[mc-asset](https://github.com/smile-minecraft/mc-asset)**：Minecraft 像素材質、3D 模型、動態貼圖與資源包工具鏈。
- **[BloodCraft](https://github.com/smile-minecraft/BloodCraft)**：零 GC 無頭 Minecraft 協定客戶端機器人。

## 開發指令

```bash
scripts/verify.sh                  # gofmt、go vet、go test -race ./...、CGO_ENABLED=0 go build ./...
go test -race ./...
go test -bench=BenchmarkOffline -benchmem ./tests/...
go build ./cmd/mc-spec
go run ./cmd/mc-spec-builder core --version 1.21 \
  --reports <reports-dir> --constraints data/constraints --out dist/core --gzip
```

`scripts/verify.sh` 是 CI 檢查的單一入口：格式檢查、vet、race 測試套件與靜態
`CGO_ENABLED=0` 建置。離線延遲基準（`BenchmarkOffline*`）與
`TestOfflineQueryLatencyP95` 持續守住知識包查詢 P95 低於 10 ms 的目標。

## 授權與版權聲明

- 程式碼採 [MIT 授權](./LICENSE)。
- 清洗版 `wiki` 知識包內容衍生自 [minecraft.wiki](https://minecraft.wiki)（**CC BY-SA 3.0**），所有查詢結果皆保留來源頁名與授權標註。
- `vanilla-src` 反編譯索引僅限使用者於本機私有生成與唯讀查詢，本專案絕不收錄或分發任何 Mojang 專有程式碼。
