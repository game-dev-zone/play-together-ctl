# pt：玩聚開發者工具

`pt` 是玩聚 PlayTogether（台灣的瀏覽器多人派對遊戲平台）給第三方開發者的指令列工具：一個指令建立已接好玩聚 SDK 的遊戲專案、在本機用模擬模式開發、上傳前檢查、產生金鑰、上傳版本。完整文件在玩聚開發者文件站 `/docs/pt`。

*`pt` is the command-line tool for third-party developers building games for PlayTogether (玩聚), a browser party-game platform in Taiwan: scaffold a project wired to the PlayTogether SDK, develop locally in mock mode, check and upload builds.*

## 安裝

**下載執行檔**（建議）：到 [Releases](https://github.com/game-dev-zone/play-together-ctl/releases) 下載對應系統的檔案，改名成 `pt` 放進 PATH。

```sh
# macOS（Apple 晶片），其他系統換成 pt-darwin-amd64、pt-linux-amd64、pt-linux-arm64、pt-windows-amd64.exe
curl -fLo pt https://github.com/game-dev-zone/play-together-ctl/releases/latest/download/pt-darwin-arm64
chmod +x pt && sudo mv pt /usr/local/bin/
pt version
```

每個版本都附 `SHA256SUMS`，可以用 `shasum -a 256 -c SHA256SUMS --ignore-missing` 檢查。

**用 Go 安裝**（Go 1.24 以上）：

```sh
go install github.com/game-dev-zone/play-together-ctl/cmd/pt@latest
```

## 五分鐘開始

### 交給 AI 助手（建議）

```sh
mkdir my-party-game && cd my-party-game
claude                           # Claude Code
```

在 Claude Code 裡依序輸入（`!` 會在終端機執行指令，並把結果放進對話）：

```
!pt                              # 讓 Claude 讀到 pt 的總覽與指令（三種開始方式、玩聚代管、pt dev）
!pt skills install               # 安裝玩聚的 skill：playtogether-new（開新遊戲）、playtogether-publish（上架到送審）
```

然後說「幫我做一款玩聚遊戲：<你想做的玩法>」。Claude 會先問你單人或多人、伺服器放哪裡（建議交給玩聚代管）等設定，用 `pt new .` 在這個資料夾建立專案、讀專案裡的平台規則，做出可以試玩的原型；你在另一個終端機執行 `pt dev` 試玩。已經有遊戲時，在遊戲資料夾做同樣兩步，然後說「幫我上架到玩聚」。

### 自己來

```sh
pt new                           # 逐步選擇名稱、畫面（建議 Godot，也可以用網頁）、多人與遊戲伺服器、方向、AI 開發模式
cd my-party-game
pt dev                           # 本機開發：啟動遊戲伺服器與本機假平台，開啟玩家分頁（多人專案 2 個、單人專案 1 個）與控制面板
make verify                      # 啟動驗證：伺服器測試、在模擬模式實際啟動一次、pt verify server、檢查要上傳的檔案
```

伺服器範本只有遊戲規則；和玩聚的接口在 SDK 的遊戲伺服器套件（Go：`third_party/playtogether-sdk-go/gameserver`；Node.js：`playtogether-server.mjs` 的 `createGameServer`）：座位綁玩家 ID、新 token 取代舊 token、離線與讓座、定期向玩聚查房間（踢人、重新開始、關房）、查不到平台時暫停新加入、回報一局（依序送出、失敗重試）、每個 IP 與每位玩家限流（429）、請求太大回 413、跨來源、`GET /healthz`；前端範本會自動重新連線。平台接口新增或修正時，`pt sdk update` 就會更新。v0.18 之前建立的專案，伺服器的 `session.go`／`limit.go` 仍可使用，但拿不到之後的更新；改用套件：`pt migrate server-kit`（步驟見玩聚開發者文件站 `/docs/game-server`）。

### 驗證遊戲伺服器和玩聚的接口

- **`pt dev`**：本機假平台代替玩聚發啟動碼、回應遊戲伺服器的 API，並**驗證簽章**（用 `keys/server.key`，還沒產生時用只供本機的暫存金鑰）。控制面板可以踢人、重新開始、關房、模擬平台連不到與時鐘偏差，並列出遊戲伺服器的每一次呼叫與錯誤原因（例如 `clock_skew`、`bad_signature`）。
- **`pt verify server`**（範本伺服器）：自動跑一遍加入、重新加入、舊局的啟動碼、踢人、重新開始、關房、平台連不到、時鐘偏差、回報一局、跨來源、413、429 與簽章，約 30 秒；`make verify` 會一起跑。
- **自己的遊戲伺服器**（`external`）：`pt dev -no-server` 只啟動假平台與控制面板，照印出的 `PT_API_URL`、`PT_KEY_ID`、`PT_KEY_FILE` 啟動你的伺服器後用面板確認。
- **AI 服務**（玩聚代管的遊戲伺服器呼叫 Anthropic、OpenAI、Gemini）：在 `playtogether.json` 申報 `"gameServer": {"ai": ["anthropic"]}`（`pt check` 會列為需要平台審核，`pt upload` 一起送出）。`pt dev` 提供本機的玩聚 AI 閘道：遊戲伺服器拿到和代管時相同的 `PT_AI_URL`、`PT_AI_TOKEN_FILE`，請求檢查也相同，金鑰用你在終端機設定的 `ANTHROPIC_API_KEY`／`OPENAI_API_KEY`／`GEMINI_API_KEY`（遊戲伺服器本身看不到這些變數）。程式用 SDK 的 `gameserver.AIBaseURL`、`gameserver.AIToken`（Node.js：`aiBaseURL`、`aiToken`）設定官方 SDK 的網址與金鑰。
- 舊的模擬模式（不經過假平台、不簽章）：`pt dev -mock`。

`PLAYTOGETHER.md` 的「素材」一節建議用 Codex 生成圖片：整套素材共用風格卡 `art/STYLE.md`（範本附一套明亮派對風格：形狀、線條、平塗上色、調色盤色碼、光線、排除項目），先做一張樣板，其他素材都用 `-i` 參考樣板生成，降低「每張各自生成」的 AI 感；生成前同時讀 `docs/content/CONTENT_PROFILE.md`（內容邊界）與 `GAMEPLAY_ECONOMY.md`（玩法宣告）、提示詞寫明平台硬性規則、看過再用，每個素材記錄在 `art/SOURCES.md`。範本內建程式合成的預設音效（網頁版 `web/sfx.js`、Godot 版 `main.gd`，沒有音檔），並接上平台的「遊戲聲音」開關；要用音檔或音樂時照「音效與音樂」一節的來源順序（程式合成 → CC0 → AI 生成付費方案 → 確認沒有登記 Content ID 的免費音樂）。

新專案附有 `Makefile`（`make` 列出所有指令：`dev`、`server`、`verify`、`check`、`keys`、`upload`，Godot 另有 `build`、`clean`），每個指令都只是包裝 `pt`。

用 Godot 開發：

```sh
pt new -client godot -server go my-godot-game   # 遊戲伺服器也可以用 -server node
cd my-godot-game
pt dev                           # 先用 Godot 無頭模式匯出網頁版，再啟動模擬模式
```

Godot 專案需要 Godot 4.3 以上與網頁匯出範本（Godot 編輯器 → 編輯器 → 管理匯出範本）。`pt` 依序找環境變數 `GODOT`、PATH 裡的 `godot`、macOS 的 `/Applications/Godot.app`。範本已設定好網頁匯出（關閉執行緒支援、載入 SDK）、玩聚外掛，並附上 Noto Sans TC 常用字子集（SIL OFL 1.1），中文不會變成方框。

### 用 AI 開發

開發者不需要了解 AI 框架、skill 或指令：在專案資料夾啟動 Claude Code（`claude`）或 Codex，直接用一般的話描述想做的遊戲或功能（「幫我做一款 4 人合作遊戲」「幫我建立第一個可玩原型」「操作手感不好」）。`pt new` 產生的規則讓 AI 自己判斷要先做創意設計還是直接實作、新遊戲先做最小可玩原型、改玩法或故事時先提出設計變更請求，完成前跑驗證。

每個專案（所有 AI 模式）都有：

| 檔案 | 內容 |
| --- | --- |
| `PLAYTOGETHER.md` | 玩聚平台規則（架構原則、iframe 執行環境、審核），**最高優先** |
| `docs/ai/AI_WORKFLOW.md` | AI 工作流程：權威順序、創意與實作的分工、自動判斷需求、先做原型、遊戲伺服器架構規則、設計變更請求、完成前驗證 |
| `docs/ai/PROJECT_CONTEXT.md` | 專案背景：畫面、方向、AI 模式、**多人與遊戲伺服器架構**、已安裝的 AI 能力、重要路徑 |
| `CLAUDE.md`、`AGENTS.md` | Claude Code 與 Codex 的入口：依序讀上面三份（有 `docs/ai/CURRENT_TASK.md` 時也讀） |
| `.claude/skills/playtogether-store/`、`.agents/skills/playtogether-store/` | `pt` 自己的 skill：請 AI「幫我準備上架資料」時的固定步驟（讀專案 → 起草 `store/listing.json` → 圖示與封面 → `pt store screenshot` 擷取截圖 → `pt check`），Claude Code 與 Codex 內容相同；`pt init` 的既有專案也有 |
| `.claude/skills/playtogether-multiplayer/`、`.agents/skills/playtogether-multiplayer/` | `pt` 自己的 skill：請 AI「幫我把這個遊戲改成多人」時的固定步驟（判斷適不適合 → **先問你多人怎麼玩** → `pt add server` → 遊戲規則搬到伺服器、前端只送操作 → `pt dev -players 3` 實際玩 → `pt verify server`）；`pt init` 的既有專案也有 |
| `.claude/skills/playtogether-publish/`、`.agents/skills/playtogether-publish/` | `pt` 自己的 skill：請 AI「幫我上架到玩聚」時一路做到送審（`pt init` → 改到 `pt check` 通過 → 上架資料 → `pt login -register`（你在瀏覽器確認）→ `pt register` → `pt upload`）；`pt skills install` 也可以把它裝到使用者層級，還沒接上玩聚的專案也能用 |

### AI 開發模式（`-mode`）

| 模式 | 內容 | 適合 |
| --- | --- | --- |
| `standard`（精靈建議） | 平台規則＋[awesome-gamedev-agent-skills](https://github.com/gamedev-skills/awesome-gamedev-agent-skills)（Apache-2.0）精選：手感、手機介面、觸控輸入、音效、素材風格一致、效能、關卡節奏、快速原型，加上 Godot 4.7 或網頁引擎（Phaser、PixiJS、three.js）的 skill | 大部分遊戲；Claude Code（`.claude/skills/`）與 Codex（`.agents/skills/`）都能用 |
| `studio` | `standard`＋[Claude Code Game Studios](https://github.com/donchitos/claude-code-game-studios)（MIT）的規劃、故事、設計流程，以及 `docs/ai/CURRENT_TASK.md`（工作契約）、`docs/ai/DECISIONS.md`（設計變更紀錄）。**只限 Godot**；流程較重、token 用量大，Studios 流程只在 Claude Code 執行 | 故事、謎題、角色扮演或規模較大的遊戲 |
| `lightweight` | 只有平台規則與工作流程文件 | 不想加任何第三方內容；`-y`、非互動與 CI 沒指定模式時的預設（不下載任何東西） |
| `custom` | 用 `-skills none\|core\|full`、`-ai studios` 自己組合 | 進階；舊參數（只給 `-skills` 或 `-ai`）等於 `custom`，結果和以前相同 |

- 第三方內容一律固定版本，下載後逐一比對內嵌清單的 SHA-256，任何一個檔案不符就停止，不留下專案資料夾；`pt` 不安裝清單以外的檔案，也不執行下載的任何程式。授權與來源記錄在 `THIRD_PARTY/`。
- 遊戲開發 skill 只收說明文件（不收 router、scripts、agents），內容不修改；和玩聚規則衝突的（Godot 多人連線、Godot 匯出、單機存檔、itch／Steam 上架）不收。`pt` 自己決定收哪些、衝突時誰優先，不安裝上游的 router。
- Claude Code Game Studios（目前 1.2.0）：
  - 開發者不用學它的指令：`CLAUDE.md` 開頭的玩聚區塊讓 Claude 自己判斷何時使用它的流程（包括實作 story 與完成檢查）。
  - `pt` 在驗證完雜湊後只調整這幾處，都有「PlayTogether（pt new 加入）」標記，記錄在 `THIRD_PARTY/claude-code-game-studios/SOURCE.md`：`dev-story`、`story-done` 改成 AI 可以自動使用；`team-release`、`release-checklist` 改成只能手動（發佈由 `pt check`、`pt upload` 與玩聚審核負責）；`project.yaml` 預先寫入嚴謹度 `minimal`、自動化程度 `guided`，並關閉它連 GitHub 檢查更新的功能（升級一律透過新版 `pt`）。上游改版導致找不到要調整的地方時，安裝直接失敗。
  - 它的 hooks 會在你的電腦上由 Claude Code 執行。
  - Godot 專案改放在專案根目錄（範本的工具需要 `project.godot` 在根目錄）；`server/`、`design/`、`docs/` 等資料夾加上 `.gdignore`，不會被打包進遊戲。

### 遊戲伺服器架構（`-game-server`）

遊戲伺服器不是上架的必要條件。專案在 `playtogether.json` 宣告架構，AI 改連線前一定要先確認，不會自行改成引擎內建多人連線、P2P 或其他架構：

| `gameServer.mode` | 意思 | 範本 `server/` 的角色 |
| --- | --- | --- |
| `playtogether-managed`（預設） | 多人遊戲，用玩聚範本伺服器的架構 | 正式遊戲伺服器的起點，要部署並填 `serverUrl` |
| `external` | 多人遊戲，你已經有自己的遊戲伺服器 | 整合參考與本機模擬，**不需要部署**；`serverUrl` 填你的伺服器 |
| `none` | 單人或畫面端就能玩（解謎、敘事、冒險、節奏、休閒等） | 本機模擬與參考，**不需要部署**；`serverUrl` 留空，也不需要遊戲伺服器金鑰（只要上傳金鑰） |

`pt check` 依宣告的架構判斷：`none` 不要求 `serverUrl`；`multiplayer.enabled: true` 卻是 `none` 會被擋（多人遊戲需要經核准的連線架構）。舊專案沒有這兩個欄位時，當成多人＋`playtogether-managed`，結果和以前相同。

### 上架資料（`store/`）

名稱、簡介、說明（**繁中與英文必填**）、標籤、人數、一局時間、給審核者的說明放在 `store/listing.json`，圖示（`icon.png`）、截圖（`screenshots/01.png`…，1–10 張，實際遊戲畫面）、選填的封面（`cover.png`）放在同一個資料夾。規格見專案裡的 `store/README.md`。

- `pt upload` 會和版本一起上傳上架資料，**平台自動裁切、縮放、重新編碼**；內容沒變時沿用上一次的修訂。只想換截圖或修說明：`pt upload -listing-only`；只上傳版本：`-no-listing`。
- `pt check` 一併檢查 `store/`：範本文字還沒改或缺圖片時只說明（`pt upload` 會只上傳版本）；長度、標籤、圖片格式、尺寸與比例錯誤是 `ERROR_SCHEMA`（`-skip-check` 不能略過）。
- `pt upload` 也會送出 `playtogether.json` 的宣告，**平台自己判斷**硬性規則與需要審核的項目（不採信本機的 `pt check`）。
- **全部交給 AI**：執行一次 `pt skills install`，在遊戲資料夾對 Claude Code 或 Codex 說「幫我上架到玩聚」，從接上專案到送審都由它完成（登入時你在瀏覽器確認）。
- **請 AI 準備**：在專案裡對 Claude Code 或 Codex 說「幫我準備上架資料」，它會照專案裡的 `playtogether-store` skill 起草繁中與英文的文字、用你的圖片生成工具做圖示（沒有工具時會請你提供）、擷取實際遊戲截圖，跑 `pt check` 到沒有錯誤，再請你確認後自己執行 `pt upload`。`pt` 本身不呼叫任何 AI，也不需要 AI 帳號或金鑰。
- **截圖**：`pt store screenshot` 用本機的 Chrome／Chromium 無頭模式擷取實際遊戲畫面，依 `playtogether.json` 的畫面方向模擬手機（直式 390×694、橫式 694×390 CSS px，觸控），輸出剛好是 1080×1920／1920×1080 的 PNG；多張時在**同一個頁面**照真實時間每隔 `-interval` 再擷取，拍到同一局的不同階段（透過 `--remote-debugging-pipe` 控制 Chrome，只用標準函式庫；Windows 還不支援）。檔名接在既有截圖後面（`-replace` 才從 01 覆寫），全黑或全白的不存檔。先啟動遊戲（`pt dev -mock`；用 `pt dev` 時把它印出的玩家分頁網址傳給 `-url`），常用參數：`-wait 8s`、`-n 3 -interval 4s`、`-locale en`、`-chrome <路徑>`（或 `PT_CHROME`）。
- `pt status`：版本與上架資料的審核狀態、退件條號與原因、正式分級（由平台審核決定；還沒審核過時顯示「尚未審核」）。
- `pt submit [-version 版本] [-replace]`：送審已經上傳、檢查通過的草稿版本（與草稿上架資料），不重新上傳。送審授權失效時，會改用 `pt login -register` 的授權。
- `pt preview [-version 版本]`：開預覽房間並印出網址，用手機在玩聚外殼裡實測上傳的版本（預設最新一個檢查通過、沒有撤回或退件的版本；只有團隊成員能進、1 小時到期；要先 `pt login`）。
- **大型遊戲**（要請玩聚開通）：`pt limits` 看這款遊戲的實際上限與已使用的空間；`pt upload` 打包前就列出超過上限的檔案，大檔案分段上傳，中斷時重新執行同一個指令會接著傳。`playtogether.json` 加上 `"assets": {"enabled": true, "dir": "assets", "lazyLoading": true}` 後，素材和程式分開上傳，沒有變更的不用重傳；遊戲用相對路徑或 `pt.launch.assetBaseUrl` 載入。`pt assets status|upload|sync|list|versions|delete` 管理素材。
- `pt withdraw`：撤回審核中的版本（和 App Store 的「從審核中移除」相同），一起送審的上架資料回到草稿，改好再送。`pt upload`／`pt submit` 遇到其他版本審核中時，會詢問要不要撤回它、改送新的（非互動環境用 `-replace`）。
- `pt login`：在瀏覽器用玩聚帳號確認短碼與團隊，取得送審授權（30 天，可以在玩聚前台的開發者頁撤銷）。之後 `pt upload` 會在檢查通過後**直接送審**版本與上架資料（`-no-submit` 只上傳）；沒登入時只上傳，可以到開發者頁預覽、調整圖片裁切、送審。`pt logout` 刪除這台電腦上的授權。上傳金鑰只能上傳、不能送審。
- **平台網址**：就是玩聚網站的網址（例如 `https://玩聚網域`），平台 API 在同一個網址的 `/v1` 底下，沒有另外的 API 網域，也不要加 `/v1`、`/api` 等路徑。`pt login`、`pt upload`、`pt status` 依序讀 `-api`、環境變數 `PT_API_URL`、`playtogether.json` 的 `platform`；不在專案裡時用 `pt login -api <平台網址>`。`platform` 還是 `pt new` 的預設值 `https://（平台網址）` 時會直接提示要改。
- 託管遊戲第一次上架必須有核准的上架資料。只改簡介、說明裡的幾個字（例如錯字）免審、直接生效，平台事後抽查。

### 內容邊界與政策宣告（`-profile`、`-table-game`）

`playtogether.json` 記錄開發者的宣告，`pt new` 依它產生 `docs/content/CONTENT_PROFILE.md` 與 `docs/content/GAMEPLAY_ECONOMY.md`（所有 AI 模式都有），AI 依它工作：

```
Platform Audience（platformAudience）：玩聚使用者 18+，是平台的使用者資格，不是遊戲內容分級
Content Profile（contentProfile）：開發期間的內容邊界（呈現強度），不是正式分級
Sensitive Content（sensitiveContent）：歷史迫害、政治壓迫、歧視描寫等敏感題材
Gameplay Policy（gameplay）：牌、骰子、籌碼、虛擬下注、牌桌類型
Economy Policy（economy）：現實經濟價值
        ↓
pt check：PASS／REVIEW_REQUIRED／ERROR
        ↓
玩聚平台審核：唯一的最終准駁者（上架、正式分級、警語、標籤、玩法是否接受）
```

| `-profile` | 內容 |
| --- | --- |
| `general`（預設） | 休閒、益智、家庭與派對：輕度衝突、低恐怖、沒有血腥與成人題材 |
| `moderate` | 中度戰鬥、恐怖、犯罪故事、少量血跡、酒吧場景、輕度粗話 |
| `strong` | 較強恐怖與戰鬥、較明顯血跡、成人故事題材、較強語言、非露骨性暗示 |
| `custom` | 在終端機逐項設定暴力、血腥、恐怖、性內容、粗俗語言、酒、菸；非互動時回錯誤 |

- **內容邊界是上限，不是要求**：AI 不會主動加入這些內容。`general`、`moderate`、`strong` 是固定值，要調整個別項目就改成 `custom`。**AI 不能自行提高內容邊界**：要加入超出邊界的內容時先提出 `CONTENT_PROFILE_CHANGE_REQUEST`，開發者同意後才改。
- **牌桌不是博彩**（Table Game ≠ Real-Money Gambling）：牌、骰子、籌碼、Bet／Call／Raise／Fold／All-in 本身不違規。`-table-game card|poker|mahjong|dice|board|slot|roulette|baccarat|other` 建立牌桌遊戲（只填常用的起始值，不含分級或准駁）。
- **描寫仇恨 ≠ 鼓吹仇恨**：歷史、政治、批判性的描寫是需要平台審核的題材，鼓吹仇恨才是硬性規則。
- `-rating` 是 v0.14 的舊寫法：`general`、`12plus`（= `moderate`）、`15plus`（= `strong`）、`custom`。

`pt check` 的結果：

| 等級 | 內容 | `pt upload` |
| --- | --- | --- |
| `ERROR_HARD_RULE` | 平台硬性規則：鼓吹仇恨、平台不收的內容；私鑰、廣告／追蹤 SDK、WebRTC、付款、麥克風、未申報的 CDN 等平台與安全架構規則 | 擋下，**`-skip-check` 不能略過** |
| `ERROR_SCHEMA` | 宣告錯誤或自相矛盾：缺欄位、拼錯的鍵、preset 被手改、牌桌欄位矛盾、`docs/content/` 的開發契約文件缺少或和宣告不一致、音效沒記錄來源 | 擋下，**`-skip-check` 不能略過** |
| `ERROR_BUILD` | 建置或本機設定：還沒匯出、沒有載入 SDK、`serverUrl`／`platform` 沒填或不一致 | 擋下，`-skip-check` 可以略過 |
| `REVIEW_REQUIRED` | 需要玩聚平台人工審核：撲克、麻將、吃角子老虎、輪盤、類百家樂、虛擬下注、下注用的籌碼（`wageringTokens`）、賭場風格、跨局或每日贈送的下注籌碼、商業模式涉及真實金錢、敏感題材；現實經濟價值（真實金錢下注、可購買下注本金、提領、兌換、可轉讓現實價值、付費隨機獎勵、經玩聚平台專用接口的點數比賽與隨機結果：由玩聚平台與律師決定，決定前正式環境不核准）；一般桌遊的計分 token（`scoreTokens`）不需要審核 | 可以送審，**不代表已批准** |
| `WARNING` | 舊格式、`policyVersion` 和這個 `pt` 的平台政策版本不同、建議事項 | 繼續 |

- `pt check` 只檢查設定檔，不判斷遊戲實際內容，不推論法律分級，也不做關鍵字偵測；`pt check -json` 輸出結果給 CI 與 AI 工具。
- 需要審核與硬性規則的清單內建在 `pt`（政策資料），玩聚平台政策改變時隨新版 `pt` 更新；`playtogether.json` 的 `policyVersion` 記錄專案同步的版本。
- 宣告經開發者確認修改後，執行 `pt content sync` 重新產生 `docs/content/` 的兩份文件並更新 `policyVersion`（宣告本身有錯誤時不產生）。
- v0.14 的 `contentRating` 仍可讀取：依 v0.14 的規則驗證，一般只有遷移提醒，明確的真錢下注、付費抽獎是需要審核（由玩聚平台與律師決定），不合法的舊值是宣告錯誤；建議用 `pt new -profile …` 建暫存專案，把 `platformAudience`、`contentProfile`、`sensitiveContent`、`gameplay`、`economy` 與 `docs/content/` 複製過去。
- `art/STYLE.md` 只管視覺風格，產生素材前同時讀 `PLAYTOGETHER.md`、`CONTENT_PROFILE.md` 與 `GAMEPLAY_ECONOMY.md`。

| 選項 | 可用值 | 說明 |
| --- | --- | --- |
| `-client` | `web`（預設）、`godot` | 遊戲前端。`web` 產生 `web/`；`godot` 產生 Godot 專案 `game/`，匯出到 `build/` |
| `-server` | `go`（預設）、`node` | 遊戲伺服器（兌換啟動碼、判定勝負）|
| `-template` | `web-go`、`web-node`、`godot-go`、`godot-node` | 舊寫法，等於同時指定上面兩個 |
| `-game-server` | `playtogether-managed`（預設）、`external`、`none` | 遊戲伺服器架構（見上方）；同時決定 `multiplayer.enabled`（`none` 是單人） |
| `-profile` | `general`（預設）、`moderate`、`strong`、`custom` | 內容邊界（見上方）；`-y`、非互動與 CI 沒指定時也用 `general`（`-rating` 是舊寫法） |
| `-table-game` | `none`（預設）、`card`、`poker`、`mahjong`、`dice`、`board`、`slot`、`roulette`、`baccarat`、`other` | 牌桌玩法（見上方）；是否能上架由玩聚平台審核決定 |
| `-mode` | `standard`、`studio`、`lightweight`、`custom` | AI 開發模式（見上方）；`studio` 沒指定畫面時自動用 Godot |
| `-skills` | `full`、`core`、`none` | 自訂：遊戲開發 skill 的範圍 |
| `-ai` | `studios`、`none` | 自訂：加入 Claude Code Game Studios（只限 Godot；只指定它時自動用 Godot） |
| `-y` | | 不詢問，沒指定的項目用預設值 |

在終端機執行 `pt new` 時，沒用參數指定的項目（名稱、畫面、是否多人與遊戲伺服器、伺服器語言、方向、AI 開發模式）會逐步詢問，最後顯示對應的完整指令。CI（環境變數 `CI` 有值）或腳本裡（不是終端機）不會詢問；沒指定 AI 模式時用 `lightweight`，不需要網路。

既有專案想改用新的 AI 工作流程：用 `pt new` 以相同設定建一個暫存專案，把 `docs/ai/`、`CLAUDE.md`、`AGENTS.md` 複製過去（`CLAUDE.md`、`AGENTS.md` 改過的話手動合併），並在 `playtogether.json` 加上 `aiMode`、`multiplayer`、`gameServer`。

不需要連線到玩聚：`pt dev` 用本機假平台；直接用瀏覽器開遊戲頁（網址沒有 `pt_dev`）時 SDK 自動進入模擬模式。

## 依遊戲類型開始

七種常見情境（單人益智、多人合作、桌遊、撲克、麻將、歷史恐怖、類吃角子老虎）的建立指令、關鍵宣告與預期的 `pt check` 結果見 [`examples/dogfood/`](examples/dogfood/)。

不確定參數怎麼選時，可以先從遊戲類型決定。下面的指令都是起點，不需要先了解 Game Studios、skill 或其他 AI 內部工具；專案建立後，在資料夾裡啟動 Claude Code（`claude`）或 Codex，直接用自然語言描述要做的遊戲即可。

內容邊界（`-profile`）是開發期間的**內容上限，不是要求**，也不等於正式分級結果：選 `strong` 不代表 AI 會主動加入恐怖、暴力或酒類，只代表遊戲需要時可以用到這個程度。不確定時用預設的 `general`，之後要提高時由開發者修改 `playtogether.json`（AI 會先提出 `CONTENT_PROFILE_CHANGE_REQUEST`）。

| 遊戲類型 | 建議畫面 | `gameServer.mode` | 內容邊界 | 建議 AI 模式 | 起始指令 |
| --- | --- | --- | --- | --- | --- |
| 單人休閒／益智／節奏 | Web | `none` | `general` | `standard` | `pt new -client web -game-server none -profile general -mode standard my-game` |
| 敘事／恐怖解謎／RPG | Godot | `none` | `strong` | `studio` | `pt new -client godot -game-server none -profile strong -mode studio haunted-game` |
| 多人派對／合作 | Web 或 Godot | `playtogether-managed` | `general` | `standard` | `pt new -client web -game-server playtogether-managed -profile general -mode standard party-game` |
| 即時競技／動作對戰 | Godot | `playtogether-managed` | `moderate` | `standard` | `pt new -client godot -game-server playtogether-managed -profile moderate -mode standard arena-game` |
| 已有自己的 Game Server | 依既有遊戲 | `external` | 依既有內容 | `standard` | `pt new -client web -game-server external -profile strong -mode standard existing-game` |
| 快速驗證玩法／Prototype | Web | `none` | `general` | `standard` | `pt new -client web -game-server none -profile general -mode standard prototype-game` |
| 牌桌／卡牌（撲克、麻將） | Web | `playtogether-managed` | `general` | `standard` | `pt new -client web -game-server playtogether-managed -profile general -table-game poker -mode standard poker-night` |

### 單人休閒、益智、節奏遊戲

先用 Web 做最小可玩版本通常最快：

```sh
pt new -client web -game-server none -profile general -mode standard my-puzzle
cd my-puzzle
claude
```

接著直接告訴 AI：

> 幫我做一款手機直式的單人益智遊戲。先定義核心玩法循環，再做一個 5 分鐘內能玩完的 Prototype。

`gameServer.mode: none` 的正式遊戲不需要部署 Game Server，也不需要 `serverKeyId` 或 `serverUrl`；專案仍會附 `server/`，只供本機模擬、SDK 範例與 smoke test 使用。

### 敘事、恐怖解謎、RPG

這類遊戲通常需要較多世界觀、關卡、謎題與故事規劃，建議用 Godot + `studio`：

```sh
pt new -client godot -game-server none -profile strong -mode studio haunted-school
cd haunted-school
claude
```

接著可以直接說：

> 我要做一款 20～30 分鐘的心理恐怖解謎遊戲，以台灣校園為背景。先規劃核心體驗、故事真相、第一組謎題與 playable vertical slice，再開始實作。

恐怖、犯罪題材建議 `strong`；暴力、血腥的程度以 `docs/content/CONTENT_PROFILE.md` 為上限。描寫歷史或政治迫害時在 `sensitiveContent` 宣告（需要平台審核，不是錯誤）；玩聚不收限制級內容。

開發者不需要自己選 Game Studios 的 agent、skill 或 slash command；Claude 會依 `CLAUDE.md` 與 `docs/ai/AI_WORKFLOW.md` 自動判斷何時先規劃、何時進入實作。

目前 `studio` 模式只支援 Godot。

### 多人派對、合作遊戲

如果沒有既有後端，先用玩聚範本 Game Server：

```sh
pt new -client web -game-server playtogether-managed -profile general -mode standard party-game
cd party-game
claude
```

接著可以說：

> 幫我做一款 4 人合作派對遊戲，每局 3 分鐘。先做一個只有單一核心玩法的可玩版本，伺服器負責判定結果、斷線重連與一局生命週期。

多人專案的正式結果、分數與可信任狀態不要只放在畫面端；AI 會依專案宣告保留玩聚的連線與 server-authoritative 架構。

### 即時競技、動作對戰

需要較多角色控制、碰撞、動畫或即時操作時，可以從 Godot 開始：

```sh
pt new -client godot -game-server playtogether-managed -profile moderate -mode standard arena-game
cd arena-game
claude
```

接著可以說：

> 幫我做一個 2～4 人即時競技 Prototype。先定義 client prediction 可以做到哪裡、哪些結果一定由伺服器判定，再做最小可玩版本與延遲／斷線測試。

不要讓 AI 自行改成 Godot Multiplayer、ENet、P2P 或其他連線框架；連線架構以 `PROJECT_CONTEXT.md` 與 `playtogether.json` 的宣告為準。

### 已有自己的 Game Server

第三方遊戲已經有後端時，不需要遷移到玩聚範本伺服器：

```sh
pt new -client web -game-server external -profile strong -mode standard existing-game
cd existing-game
claude
```

接著可以說：

> 這個專案已有正式 Game Server。先閱讀現有 protocol、登入、session 與測試方式，保留目前架構，只補上 PlayTogether 需要的啟動碼兌換、SDK 與平台生命週期整合。

`external` 模式下，`server/` 仍會產生，但只作為玩聚整合參考與本機模擬；正式環境使用開發者自己的 Game Server，`serverUrl` 填它的對外網址。`-profile` 依既有遊戲的實際內容選（範例用 `strong`）。

### 快速驗證新玩法

還不確定遊戲值不值得做完整版本時，先用 Web + `standard` 做最小 Prototype：

```sh
pt new -client web -game-server none -profile general -mode standard prototype-game
cd prototype-game
claude
```

例如：

> 我有一個玩家控制龍捲風吸收物件並破壞場景的點子。先不要做完整遊戲，幫我定義核心循環與成功標準，只做能驗證「控制龍捲風是否有趣」的第一個 Prototype。

預設流程是：

**概念 → 核心循環 → 最小可玩版本 → 實際遊玩 → 再決定是否擴充**

> **CI／自動化提醒**：`pt new -y`、非互動環境或 CI 在沒有明確指定 `-mode` 時，預設使用 `lightweight`，不下載任何第三方 AI 內容；需要 skill 或 studio 時請明確指定 `-mode standard` 或 `-mode studio`。沒有指定 `-profile` 時預設 `general`（和精靈相同）；`-profile custom` 只能在終端機逐項設定。

## 指令

| 指令 | 說明 |
| --- | --- |
| `pt new [-client web\|godot] [-server go\|node] [-orientation portrait\|landscape\|any] [-game-server playtogether-managed\|external\|none] [-hosting playtogether] [-mode standard\|studio\|lightweight\|custom] [-skills none\|core\|full] [-ai studios] [-platform 平台網址] [-y] [名稱\|.]` | 建立新專案（`.`：在目前的空資料夾建立，名稱預設用資料夾名稱，`-name` 指定）（前端＋遊戲伺服器，已接好 SDK、模擬模式、跨來源設定、AI 工作流程）；`-orientation` 選直式、橫式或兩者都支援（預設直式）；`-hosting playtogether` 把 Go 遊戲伺服器交給玩聚代管（`pt upload` 連同伺服器一起上傳，不用自己部署；要平台開通，在終端機會詢問） |
| `pt dev [-addr 127.0.0.1:8090] [-players N] [-no-server] [-site 網址] [-mock] [-smoke]` | 本機開發（Godot 專案會先匯出）：啟動範本／參考伺服器與本機假平台（驗證簽章、控制面板），開啟玩家分頁，預設多人專案 2 個、單人專案（`multiplayer.enabled: false`）1 個，`-players` 可以明確指定；`-no-server` 只啟動假平台（接自己的遊戲伺服器）；`-mock` 舊的模擬模式；`-smoke` 啟動驗證：啟動、確認首頁與 SDK 載入得到後結束 |
| `pt verify server [-json] [-start-action 操作] [-round-wait 時間]` | 用本機假平台自動驗證範本伺服器和玩聚平台的接口（只支援 `playtogether-managed`） |
| `pt build` | Godot 專案：用無頭模式匯出網頁版到 `build/` 並放上 SDK 轉接檔（網頁專案不需要） |
| `pt check [-local] [建置資料夾]` | 上傳前檢查：SDK、私鑰、廣告與追蹤工具、WebRTC、遊戲伺服器架構與網址設定、AI 服務申報（`gameServer.ai`）、音檔都記錄在 `art/SOURCES.md`；`-local` 在部署前使用，`platform`、`serverUrl` 還沒填只提醒；`gameServer.mode: none` 不需要 `serverUrl` |
| `pt keygen -purpose upload\|server [-out 檔案]` | 產生 Ed25519 金鑰；私鑰只在你手上（第一次通常用 `pt register` 自動產生並登記；換金鑰時把公鑰貼到開發者頁的「金鑰」） |
| `pt login -register` | 另外取得建立遊戲與管理金鑰的權限（團隊擁有者、管理者在瀏覽器同意；7 天，和送審授權分開保存） |
| `pt init [-name 代號] [-web 資料夾] [-client web\|godot] [-game-server external\|none] [-profile …] [-y]` | 把**不是 `pt new` 建立的既有專案**接上玩聚：只新增 `playtogether.json`、`docs/content/` 的宣告文件、`store/` 上架資料範本、準備上架資料的 AI skill（`.claude/skills/`、`.agents/skills/` 的 `playtogether-store`）與 `.gitignore` 的 `keys/`，已經存在的檔案不覆寫、不動原本的程式；已經接上玩聚的專案再執行只補上缺少的 skill 與 `store/` 說明。上傳資料夾自動找有 `index.html` 的 `web`、`dist`、`build`、`public`；SDK 由你自己管理（`pt sdk export`）。之後和新專案一樣 `pt register`、`pt upload` |
| `pt add server -server go\|node [-hosting playtogether]` | `pt init` 接入的既有專案（例如單機遊戲）加上玩聚的範本遊戲伺服器，準備改成多人聯機：寫入 `server/`（範本＋SDK 的遊戲伺服器套件）與網頁前端的連線小工具 `multiplayer/playtogether-net.js`，`playtogether.json` 改成範本伺服器（之後 `pt dev`、`pt verify server` 都適用，`pt sdk update` 只更新伺服器的 SDK）；不動原本的遊戲程式。遊戲規則怎麼搬見 `playtogether-multiplayer` skill。適合回合制、問答、派對類；即時動作與物理同步不適合直接改 |
| `pt skills install`／`pt skills uninstall` | 把玩聚的 skill 裝到 `~/.claude/skills/` 與 `~/.agents/skills/`（`pt install skills` 也可以）：`playtogether-new`（空資料夾說「幫我做一款玩聚遊戲」：先問設定、`pt new .`、讀平台規則、做出可試玩的原型）、`playtogether-publish`（說「幫我上架到玩聚」：從 `pt init` 一路做到送審，只在登入授權等需要你本人時停下來）。pt 更新後重跑會更新 skill |
| `pt register [-title 名稱]` | 建立草稿遊戲（代號是 `playtogether.json` 的 `name`）並登記金鑰：沒有私鑰會自動產生、只送公鑰，金鑰 ID 寫回 `playtogether.json`；上次沒收到回應時重新執行會接手已建立的遊戲 |
| `pt upload -version <版本> [-notes 說明] [-no-build] [-orientation portrait\|landscape\|any]` | 上傳版本（設定從 `playtogether.json` 讀，包括畫面方向；Godot 專案先匯出；上傳前自動檢查） |
| `pt store screenshot [-url 網址] [-wait 5s] [-n 張數] [-interval 3s] [-locale en] [-o 資料夾] [-replace] [-orientation portrait\|landscape] [-chrome 路徑]` | 用本機 Chrome／Chromium 無頭模式擷取實際遊戲畫面，存成上架截圖（`store/screenshots/`，尺寸剛好符合規格、不覆寫既有截圖） |
| `pt sdk status` | 比較專案的 SDK、這個 `pt` 內嵌的 SDK、最新版 `pt` 內嵌的 SDK，並列出被修改過的 SDK 檔案 |
| `pt sdk update [-force] [-overwrite-modified]` | 把專案裡的 SDK 更新成這個 `pt` 內嵌的版本（專案的 SDK 比較新時不會降版，除非 `-force`；SDK 檔案被改過時停下來，`-overwrite-modified` 才覆蓋） |
| `pt upgrade [-dry-run] [-y] [-delete-removed]` | 把範本檔案（`PLAYTOGETHER.md`、`CLAUDE.md`、`AGENTS.md`、`docs/ai/`、`Makefile`、`.gitignore`、`pt` 的 skill）更新成這個 `pt` 的版本：先列計畫再套用，沒改過的換新、改過的寫成 `<檔名>.pt-new`、新的範本檔補上；遊戲本身的檔案不碰。依據 `.pt/generated.json`（請放進版本控制）；v0.24 之前建立的專案先 `pt upgrade -init` |
| `pt migrate server-kit [-apply]` | v0.18 之前的專案改用 SDK 的遊戲伺服器套件：先寫出新範本 `server/main.go.pt-new` 與 `.pt/migrate-server-kit.md`（要改的每一行）；搬好後 `-apply` 備份並刪除 `session.go`、`limit.go`，確認可以編譯（失敗會還原） |
| `pt sdk export <資料夾>` | 把 SDK 檔案（瀏覽器、Godot、Go、Node.js）寫到資料夾，接到不是 `pt new` 建立的既有專案 |
| `pt version` | 顯示 `pt` 與內嵌 SDK 的版本，並檢查有沒有新版 |

## 這個 repo 裡有什麼

| 路徑 | 內容 |
| --- | --- |
| `cmd/pt/` | `pt` 的原始碼（只用 Go 標準函式庫） |
| `cmd/pt/templates/` | `pt new` 的專案範本 |
| `cmd/pt/assets/sdk/` | 內嵌的玩聚 SDK（瀏覽器、Node.js、Go），由玩聚從 SDK 原始碼同步，請不要直接修改 |
| `scripts/` | CI 用：只下載 Godot 網頁匯出範本、在瀏覽器測 Godot 範本握手；`ccgs-manifest.py` 產生 Claude Code Game Studios 的檔案清單 |
| `internal/playtogether/` | `pt` 自己用的 Go SDK（上傳時的請求簽章），同樣由玩聚同步 |

## 回報問題

### 新版提醒

在終端機執行 `pt` 指令時，最多一天檢查一次 GitHub 上最新的 `pt` 版本，有新版就在指令結束後提醒一行（附更新方式）。只讀 GitHub 的「最新版本」頁面轉址，不送任何專案資料，也不會自動下載或替換執行檔。CI（有 `CI` 環境變數）、輸出不是終端機、自己編譯的版本不檢查；`PT_NO_UPDATE_CHECK=1` 可以關閉。`pt version` 會立即檢查一次。更新 `pt` 後，在專案裡執行 `pt sdk update` 把 SDK 換成新版。

SDK 只隨 `pt` 發佈：`pt sdk status` 會查最新版 `pt` 內嵌的 SDK 版本。在專案裡執行 `pt dev`、`pt build` 時，專案的 SDK 比這個 `pt` 內嵌的舊（或新）會提醒一行；`pt check`、`pt upload` 列為警告，不會擋下上傳。

使用上的問題或建議請開 [Issue](https://github.com/game-dev-zone/play-together-ctl/issues)。**資安問題請不要公開開 Issue**，見 [SECURITY.md](SECURITY.md)。

## 授權

[MIT](LICENSE)
