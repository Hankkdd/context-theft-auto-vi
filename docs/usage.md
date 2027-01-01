# CTA VI 用法細節

第一次用先看 [README](../README.md)。

## 隔離環境

`check` 和 `run` 都照專案根目錄的 `cta.yaml`，會先複製一份 git 看得到的檔案，再到容器裡跑：

- **連不到外面**：網路只有本機迴路，連不到外部網站，也連不到這台主機上的服務。只有 `setup` 有網路，用來下載套件。
- **讀不到密碼**：被 gitignore 的檔案（例如 `.env`）不會複製進去。
- **改不到專案**：裡面改的是複本。
- **服務自動開關**：資料庫之類的服務每次開新的，用完就刪。

這擋的是檢查和試跑時的意外，不是惡意程式。agent 直接在主機上執行的指令不受限制。

## 少跑幾次

改到一半不用每次都跑完整檢查：

| 什麼時候 | 指令 |
|---|---|
| 改到一半 | `cta check -since HEAD`：只查和還沒 commit 的改動有關的 |
| 有 commit 了，想查整個分支 | `cta check -since origin/main` |
| 完整檢查紅了一項 | `cta check 測試`：只跑 `cta.yaml` 裡叫這個名字的，可以給好幾個 |
| 交付前 | `cta check`：全部都查 |

- 同樣的內容已經全過，`cta check` 直接顯示那次的結果，不排隊也不重跑。上次沒過、或加了 `-again` 就照樣跑。結果會受時間或映像更新影響時用 `-again`。
- 只跑一部分的結果不記錄，`cta report` 不認。部分檢查一樣要排隊。
- `-since` 只跑有設 `related` 的項目，改過和新增的檔名從 `"$@"` 拿，刪掉的不在裡面。一定要加引號，檔名才不會被拆開。例如 vitest：

```yaml
  - name: 測試
    run: pnpm test
    related: pnpm exec vitest related --run --passWithNoTests "$@"
```

vitest 3.0.8 有個問題：專案根目錄有資料夾和套件同名（例如 `eslint/`），測試又引用那個套件，`related` 會報 `EISDIR`。把資料夾改名就好。

`related` 只看得到程式之間的引用，讀檔案或看時間的測試可能漏掉，所以不能代替交付前那次。有 `baseline` 的項目不能設 `related`。為什麼這樣做，見[決定紀錄](decisions/less-rechecking.md)。

## 排隊和核心上限

同一個使用者的重工作排同一個隊伍，不分專案，先到先跑：

| 指令 | 要不要等 |
|---|---|
| `cta check` | 自動排隊，獨佔 |
| `cta queue -- <指令...>` | 排隊，獨佔。給打包、整套端對端測試這類在主機上跑的重工作 |
| `cta queue -share -- <指令...>` | 排隊，最多兩件一起跑，不和獨佔的一起。給多半在等畫面的工作 |
| `cta limit -- <指令...>`、`cta run -- <指令...>` | 不排，只限制核心。給只跑幾個測試檔的時候 |

- 等的時候會印「前面 1 件：demo w145（cta check），已跑 3 分鐘」，前面的人變了才再印。
- `cta queue status` 列出現在誰在跑、誰在等，自己不會排進去。真的要排一個叫 `status` 的指令，寫 `cta queue -- status`。
- `check` 排到才複製檔案，等的時候改的內容也會檢查到。
- `queue`、`limit` 和 `run` 回傳指令自己的結束碼，被訊號結束是 128 加訊號。排隊時被中斷是 2。
- 中斷或當掉時，先收掉那件工作的子程序，位子才讓給下一件。正常結束後留在背景的程序不會動。
- `queue` 裡面可以再跑 `cta check`，不會自己等自己。`-share` 裡面不行，會直接報錯。

核心上限寫在 `os.UserConfigDir()/cta/machine.yaml`，例如 Linux 的 `~/.config/cta/machine.yaml`。沒有這個檔案就不限制：

```yaml
cpus: 0-3,8-11    # 核心編號，不是數量；用 lscpu --extended 看有哪些
```

上面每個指令和它們開的容器都只能用這些核心，所以全部加起來也不會超過。沒有經過 `cta` 的指令，包括自己下的 `docker run`，不受限制。為什麼這樣做，見[決定紀錄](decisions/queue.md)。

## 設定

[cta.yaml](../cta.yaml) 是沒有服務的例子。加一個資料庫：

```yaml
env:
  TEST_DSN: postgres://app:app@127.0.0.1:5432/app_test
services:
  - name: postgres
    image: postgres:17-alpine
    env: {POSTGRES_USER: app, POSTGRES_PASSWORD: app, POSTGRES_DB: app_test}
    tmpfs: [/var/lib/postgresql/data]
    ready: pg_isready -h 127.0.0.1 -U app -d app_test
```

- `forbid`：指令成功，但輸出有符合的行也算失敗。用來抓被安靜跳過的測試。
- `baseline`：給會列出問題的指令用，值是相對於專案根目錄的檔案。規則在下面。
- `related`：給 `cta check -since` 用的指令，見[少跑幾次](#少跑幾次)。
- `show`：失敗時只印符合的行，完整輸出另存成檔案。
- `timeout`：一項檢查的時間上限，預設 10 分鐘。
- `/tmp`：在記憶體裡，每項檢查各自一份，上限 8 GB。
- `/cache`：跨次保留，放套件和編譯快取，同名專案共用。

## 只准變好：`baseline`

指令成功時，輸出（stdout 和 stderr）的每個非空白行是一個問題。基準檔記已經接受的問題，一行一個，`#` 開頭是註解；不在裡面的就算失敗。沒有要接受的問題也要有空檔。

- 位置不算：`:行:欄`、`:行:`、`:行-行`，以及行首或空白後的 `行-行`。程式移行不會變成新問題。
- 前後沒有英數和底線的數字，每個都不超過基準的對應數字才算舊問題。`(63 > 60)` 已接受，變 64 就擋，變 61 就過。
- 一行基準只抵一個問題。修掉一個、又多一個，總數一樣也擋。
- 確定要留的新問題，把印出的行原樣貼進基準檔，並在 PR 說明原因。
- 基準裡對不到問題的行，檢查照過，但會列出來提醒刪掉。

## 套到專案

在 git repo 根目錄跑 `cta init go` 或 `cta init node`；不給範本名稱會列出有哪些。它只複製檔案、把名稱換成資料夾名：已經存在的檔案一律不動並列出來，不 commit。做完照它印的「接下來」走：先填 `docs/architecture.md` 給人核准，再跑 `cta check`，全過才寫功能。

範本帶 `AGENTS.md`、架構與決定紀錄的骨架、`cta.yaml`、依賴方向檢查和技術債檢查。依賴方向是 `core`、`features/<功能>`、`external/<外部東西>`：啟動程式能引用全部，其他只能引用 `core` 和自己。go 放在 `internal/`，由 `internal/boundaries_test.go` 檢查；node 放在 `src/`，由 eslint 檢查。

舊專案的既有問題：go 把 `cta check` 印出的技術債貼進 `scripts/debt.baseline`；node 用 eslint 的 `--suppress-all` 記進 `eslint-suppressions.json`。依賴方向的違規，go 沒有放行清單，要改掉。

範本在 [templates](../templates)，一種一個資料夾，加新的不用改程式。`common` 每種都會複製；`_next.txt` 只印出來；檔名的 `.tmpl` 複製時拿掉。

## 技術債檢查

[scripts/debt.sh](../scripts/debt.sh) 印出重複程式、過長函式、複雜度超標、超過 300 行的 Go 檔案（都不含測試檔）和 go.mod 的直接依賴。函式的門檻在 [.golangci.yml](../.golangci.yml)。已接受的在 [scripts/debt.baseline](../scripts/debt.baseline)。這支腳本和 go 範本是同一個檔案（`scripts/debt.sh` 是連結）。node 範本改用 eslint 內建規則直接擋。

## 結果貼到 GitHub

順序是 `cta check` → commit → push → `cta report`。`report` 在 HEAD 上設名為 `cta check` 的 commit status，PR 上看得到。需要 [GitHub CLI](https://cli.github.com)（先 `gh auth login`）。

- 結果用內容認（git tree 雜湊，從實際檢查的複本算）。檢查後又改過、或只 commit 一部分，就當沒檢查過。
- 紀錄放在 `~/.cache/cta/.results`，只有摘要，留最新 500 筆。`cta run`、只跑一部分、用 `-config` 指定設定檔、被中斷或跑不起來的那次不記。
- 結束碼：0 貼了 success，1 貼了 failure，2 沒貼成（會說原因）。
- 只支援 github.com，remote 網址要直接寫 `github.com`（不認 SSH 主機別名）。
- 這個狀態是跑檢查的機器自己回報的，不能當成防作弊的把關。

## 選派工模型

[固定模型考題](../eval/README.md) 提供功能、除錯和行為修改三題。評分結果不會自動改寫個人模型設定。

`cta model 寫程式` 會印出建議、其他候選的順位原因和可交給派工工具的 JSON 參數。`cta model` 會列出工作類型與各帳號額度。兩種用法都可以在任何目錄執行，只讀個人設定和本機額度快取。

個人設定放在 `os.UserConfigDir()/cta/models.yaml`，例如 Linux 的 `~/.config/cta/models.yaml`。可從 [models.example.yaml](../models.example.yaml) 開始，或用 `cta model -config 檔案 寫程式` 指定位置。

- `accounts` 的 `id` 和 `effort_option` 填派工工具用的 provider ID 和強度欄位。額度來源 `quota` 支援 Claude JSON 檔和 Codex 的 sessions 目錄，路徑可用 `~/`。Codex 會從每份近期工作階段紀錄的尾端找最新完整事件，取其中事件時間最新的一筆。近期指檔案修改時間距最新檔案 24 小時內。
- `resets` 可填快取尚未反映的已知重置時間，用 RFC3339。已到的重置會清掉舊用量，未到的重置只縮短一天以上的視窗。
- `jobs` 按工作類型列出能做好該工作的候選，做得越好排越前面，填帳號、模型、強度和依據 `why`。選填 `until` 表示用本地日期算的最後可用日，選填 `cost` 表示同一類工作的相對花費，未填的排在有填的後面。
- 短視窗用到 85% 或長視窗用到 95% 就暫停使用該帳號。其餘依長視窗餘裕分成用不完、正常、吃緊，先用前面那類。用不完的額度重置就沒了，所以照設定順序選最好的；其他兩類選最便宜的，同價再比餘裕和設定順序。額度缺失按正常分類，並印出警告。超過 6 小時的快取會標示資料年齡。
- 結束碼 0 表示列出狀態或有可用候選。1 表示全部帳號暫時沒額度，會列出最早可用的候選及恢復時間。2 表示工作類型不存在、沒有候選或設定有誤。

## 收 agent 的意見

`cta feedback "一句話"` 把意見記在 `~/.local/state/cta/feedback.jsonl`（只存本機，最多 500 字），`cta feedback` 列出全部。`cta report` 成功後會提醒一次，所以各專案的 `AGENTS.md` 不用另外寫。為什麼這樣收，見[決定紀錄](decisions/agent-feedback.md)。
