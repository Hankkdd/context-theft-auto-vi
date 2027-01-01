# Context Theft Auto VI（CTA VI）

讓人和 AI agent 用同一個指令檢查每個專案的命令列工具。指令是 `cta`。

AI 寫程式很快，但每個專案的檢查方式都不一樣，agent 常常漏跑，或在你的電腦上跑出意外。CTA VI 的做法：

- **一個指令**：格式、測試、編譯等檢查都寫在專案的 `cta.yaml`，跑 `cta check` 就全部同時檢查。
- **在容器裡跑**：檢查用的是專案的複本，連不到網路，也看不到 `.env` 之類被 gitignore 的檔案。
- **只准變好**：舊專案既有的問題可以先記下來，之後只擋新的。
- **不搶資源**：同時有好幾個專案要檢查時自動排隊，一次跑一件。
- **有範本**：`cta init` 幫專案放好檢查設定、架構規則和給 agent 看的說明。

這擋的是意外，不是惡意程式。agent 直接在主機上執行的指令不受限制。

## 安裝

需要 Linux、git、[Go](https://go.dev/dl/) 1.26 以上，以及不用 `sudo` 就能執行的 Docker。

```bash
git clone https://github.com/Hankkdd/context-theft-auto-vi.git
cd context-theft-auto-vi
go build -o ~/.local/bin/cta ./cmd/cta
cta        # 印出用法就是裝好了
```

找不到 `cta` 的話，把 `~/.local/bin` 加進 `PATH`。更新：`git pull` 後再跑一次 `go build`。

## 開始用

在自己的專案（要是 git repo）根目錄：

```bash
cta init go      # Go 專案；TypeScript 用 cta init node
```

它只新增檔案，已經有的不會動，也不會 commit。照它印出的「接下來」做完，再跑：

```bash
cta check
```

第一次要下載映像和套件，會比較久。全部通過時結束碼是 0，有檢查沒過是 1，跑不起來是 2。

其他語言不需要範本，自己在根目錄寫一份 `cta.yaml` 就能用。例如 Python：

```yaml
name: my-app
image: python:3.13
env:
  PYTHONPATH: /cache/py
setup: pip install --target /cache/py --upgrade pytest   # 只有這一步有網路
steps:
  - name: 測試
    run: python -m pytest
```

要讓 AI agent 也照著做，在專案的 `AGENTS.md` 或 `CLAUDE.md` 加一句：「完成前跑 `cta check`，沒過就修到過。」（範本已經寫好）

## 全部指令

| 指令 | 做什麼 |
|---|---|
| `cta check` | 跑專案的全部檢查；內容沒變而且上次全過就不重跑 |
| `cta check -since HEAD` | 改到一半用，只查和還沒 commit 的改動有關的 |
| `cta check <項目...>` | 只跑這幾項，例如上次沒過的 |
| `cta run -- <指令...>` | 在同樣的隔離環境裡試跑一個指令 |
| `cta queue -- <指令...>` | 排隊，輪到才在主機上跑這個指令 |
| `cta queue status` | 列出現在誰在跑、誰在等 |
| `cta limit -- <指令...>` | 不排隊，只限制能用的核心 |
| `cta init <範本>` | 把範本套到目前的專案；不給名稱會列出有哪些 |
| `cta report` | 把檢查結果貼到 GitHub 的 commit 上，需要 [GitHub CLI](https://cli.github.com) |
| `cta model [工作類型]` | 照個人設定和剩餘額度，建議用哪個 AI 帳號和模型 |
| `cta feedback "一句話"` | 記下使用時哪裡不順，只存在自己的電腦 |

`report`、`model`、`feedback` 是選用的，不設定也不影響檢查。

## 更多說明

- [用法細節](docs/usage.md)：`cta.yaml` 的欄位、怎麼少跑幾次、排隊和核心上限、資料庫等服務、既有問題怎麼記、模型設定
- [設計和理由](docs/spec.md)、[決定紀錄](docs/decisions)
- [研究框架](docs/research.md)和[考題結果](docs/exams.md)：哪些架構做法真的幫到 agent，包含沒效的
- [Discord 訊息格式](docs/discord.md)：通知和 bot 共用的排版、顏色、連結寫法
- [沙箱規格](docs/sandbox-spec.md)：還沒做

## 授權

[MIT](LICENSE)
