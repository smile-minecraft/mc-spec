[English](./README.md) | 繁體中文

# mc-spec

**高頻、離線、查詢延遲低於 10 ms 的唯讀 Minecraft 全方位知識引擎（Go + 純 Go SQLite FTS5），提供 CLI 與 MCP 介面查詢協定封包、Registry、核心 API、清洗版 Wiki 機制與跨版本結構比對。**

`mc-spec` 是 `smile-minecraft` 四核心 AI Agent 自動化開發聯盟的唯讀知識層，與 [mc-dev-serve](https://github.com/smile-minecraft/mc-dev-serve)、[mc-asset](https://github.com/smile-minecraft/mc-asset) 及 [BloodCraft](https://github.com/smile-minecraft/BloodCraft) 透過 CLI 與 MCP 協作，消除跨版本開發時的 API 幻覺、過時呼叫與封包欄位錯誤。

> **專案狀態**：初期架構骨架（`v0.0.1-dev`）。核心規格與 Phase 2 實施計畫已建立，正依序推進 SQLite FTS5 引擎、四大知識包管線與 CLI/MCP 實作。

## 核心架構特色

- **Go 單一靜態執行檔（`CGO_ENABLED=0`）**：編譯為約 10–15 MB 零依賴原生執行檔，直接執行於 macOS / Linux / Windows 宿主機（無需 Docker），啟動與查詢皆低延遲。
- **純 Go SQLite FTS5（`modernc.org/sqlite`）**：採確定性 BM25 全文檢索，不依賴向量資料庫（Vector DB）、外部服務或 Embedding API Key，針對精確符號與封包可達 5–10 ms 離線查詢，並天然支援跨版本 `.db` 結構比對（`diff-version`）。
- **四大模組化離線知識包**（本機快取於 `~/.cache/mc-spec/`）：
  - **`core`（預設必裝）**：Mojang Data Generator `reports/`（blocks、registries、packets、commands、tags）、精確封包 Schema 與人工維護之核心約束規則庫（如 Folia 執行緒邊界、1.20.5+ Data Components 遷移規則）。
  - **`wiki`（全方位知識）**：清洗版 `minecraft.wiki`（CC BY-SA 3.0，含原 `wiki.vg` 協定文件），自動剔除 Bedrock 專屬段落、Trivia、畫廊與冗長歷史紀錄，以「頁面 > 章節」細粒度建索引並附帶來源頁名與授權標註。
  - **`docs`（生態文件）**：Paper / Folia 官方文件與 Javadoc、Adventure / MiniMessage 文件、PumpkinMC Docs 與 Rustdoc JSON（保留 `Deprecated` 標記與替代建議）。
  - **`vanilla-src`（嚴格本機私有）**：於本機以 Vineflower + Mojang 官方 Mappings 反編譯原版 `server.jar` 並建立於 `~/.cache/mc-spec/local-src/`，**絕不入版控、絕不對外分發**。
- **防 Context 爆炸與權威層級設計**：
  - **兩段式查詢（Summary First, Drill-down On Demand）**：搜尋類工具預設僅回傳 Top-K 精簡簽章或章節摘要，鎖定目標後再拉取單一章節或方法片段（預設上限 120 行）。
  - **明確資料權威層級**：第一權威（`core` + 本機 `vanilla-src`）> 第二參考（`wiki` + `docs`）> 最終裁判（`mc-dev-serve` + `BloodCraft` 實機雙服差分結果）。

## 規劃 CLI 與 MCP 工具面

所有 CLI 指令皆支援 `--json`，並由 `mc-spec mcp`（stdio）共用底層 SQLite FTS5 引擎：

| CLI 指令 | MCP Tool | 功能說明 |
| --- | --- | --- |
| `mc-spec sync` | `spec_sync` | 按需下載或同步指定版本與知識包（`core`、`wiki`、`docs`）至本機快取 |
| `mc-spec index-vanilla` | *（本機 CLI）* | 於本機下載原版 `server.jar` 與 Mappings 並以 Vineflower 建立私有反編譯索引 |
| `mc-spec packet` | `spec_lookup_packet` | 回傳精確封包 ID、方向（`c2s`/`s2c`）、欄位結構與資料型別定義 |
| `mc-spec registry` | `spec_lookup_registry` | 回傳 Registry ID、方塊狀態與預設屬性 |
| `mc-spec api` | `spec_lookup_api` / `spec_read_symbol` | 兩段式查詢核心 API 簽章、Deprecated 標記與替代方案 |
| `mc-spec wiki` | `spec_search_wiki` / `spec_read_wiki_section` | 兩段式搜尋與精準讀取清洗版 `minecraft.wiki` 單一章節（CC BY-SA 3.0） |
| `mc-spec constraints` | `spec_check_constraints` | 回傳目標核心與版本的執行緒安全與版本遷移必守規則 |
| `mc-spec diff-version` | `spec_diff_version` | 直接比對兩版 `.db`，列出跨版本破壞性變更清單 |
| `mc-spec vanilla` | `spec_search_vanilla` | 檢索本機私有反編譯索引並精準讀取原版實作片段 |

## 生態系成員

- **[mc-dev-serve](https://github.com/smile-minecraft/mc-dev-serve)**：單容器多測試服 Docker 沙盒、CLI 與 MCP 控制面。
- **[mc-asset](https://github.com/smile-minecraft/mc-asset)**：Minecraft 像素材質、3D 模型、動態貼圖與資源包工具鏈。
- **[BloodCraft](https://github.com/smile-minecraft/BloodCraft)**：零 GC 無頭 Minecraft 協定客戶端機器人。

## 開發指令

```bash
go test -race ./...
go build ./cmd/mc-spec
```

## 授權與版權聲明

- 程式碼採 [MIT 授權](./LICENSE)。
- 清洗版 `wiki` 知識包內容衍生自 [minecraft.wiki](https://minecraft.wiki)（**CC BY-SA 3.0**），所有查詢結果皆保留來源頁名與授權標註。
- `vanilla-src` 反編譯索引僅限使用者於本機私有生成與唯讀查詢，本專案絕不收錄或分發任何 Mojang 專有程式碼。
