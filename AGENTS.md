# Context Theft Auto VI（CTA VI）

用同一個指令檢查每個專案的工具，Go 寫的。設計和理由見 `docs/spec.md`，用法見 `README.md` 和 `docs/usage.md`。

- `internal/project`：讀設定、複製檔案。最底層。
- `internal/box`：用 Docker 開隔離環境。
- `internal/queue`：讓重工作排隊、收掉中斷工作的子程序。不認得 Docker。
- `internal/check`：同時跑各項檢查、整理結果。不認得 Docker。
- `internal/record`：用 git tree 雜湊記檢查結果。
- `internal/github`：用 `gh` 設 commit status。只有 `cmd/cta` 認得它。
- `internal/model`：讀個人模型設定、計算派工順位。
- `internal/quota`：讀本機額度快取，統一成視窗資料。
- `internal/feedback`：在本機收 agent 的使用意見。
- `internal/scaffold`：`cta init` 複製範本。不認得任何語言。
- `templates`：範本檔案，一種一個資料夾。
- `cmd/cta`：組裝。

## 規矩

- 程式不認得任何語言或專案，差異都寫在各專案的 `cta.yaml`。
- repo 不放真實的服務名、帳號、主機名稱、email。
- 註解寫中文，只寫程式看不出來的理由。

## 檢查

```bash
go run ./cmd/cta check
go test -count=1 -tags docker ./internal/box ./cmd/cta    # 需要真的 Docker，改到 box 或 templates 時要跑
```
