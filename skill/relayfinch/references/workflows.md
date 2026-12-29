# 操作與故障處理

- `threads` 列出目前歸屬的 Thread，`status` 列出任務，`inspect TASK` 查看 Turn、活動證據和程序資訊。必要時用 `result TASK` 取回原文。Token 為原生回報，缺值未知，cached 已計入 input。沒有 Console 證據時說明「額度尚未驗證」。
- `send THREAD --request-id R3 "延續工作"`。功能返工另帶 `--parent-task 上一筆TASK`，沿鏈保留各次驗收。可按配置手選 `--effort high` 或 max，禁止改模型和端點。develop 可顯式加 `--timeout-seconds 1800` 或 `3600`，僅對本次嘗試生效，send 不繼承父任務時限且省略回預設 1800 秒；explore 不接受顯式時限。相同 request ID 內容與時限不同會衝突，非法值或給 explore 加時限會拒絕且不建立任務。第三次仍失敗可自行接管，於最後一筆 review 記錄 fail 和接管理由。使用者限定外部模型時停止並回報。
- 就緒診斷區分目錄/身份、專案許可/程式變化、自檢、憑證、暫停、專案設定衝突、並發及工具/離線快取，無法查證時標 unknown；新工作樹不沿用其他目錄許可。
- 回執遺失用同 ID 同內容重查，不知道 ID 先查 status 和 collect。忙碌不會排隊。方向修正用 `steer TASK "補充"`。控制回執只表示已排入，核對 Turn 與結果。停止先 `interrupt TASK`，必要時 `kill TASK`，等待終態。中斷不能撤銷副作用或保證停止計費。
- uncertain 保留名額，缺少回執保持不確定和恢復語義，不因無 Turn 認定 interrupted。查 inspect、實際程序、工作區和外部副作用。確認程序已退出才用 `recover TASK` 查原歷史，不重送。仍無證據時先核實無殘留寫入，經人工決定用 `resolve TASK checked-side-effects` 記為中斷。不得猜測、掃殺程序或自動重跑。
- 認證、資格、額度、限流、連線問題會暫停新派發。回報任務與原因，重設時間缺失標未知。不得偷偷接手或轉按量。使用者確認問題解除後才 `unpause`。
- `retire THREAD` 停用閒置 Thread，`revoke` 撤銷當前授權，`disable` 暫停這台主機同使用者的新派發。先核對所有會話的在途工作，再移除自己安裝的 Skill 和 Hook。保留帳本、Home、交付。恢復使用前檢查外部寫入，再 `enable`。
- 非同步通知可選，需要主控已信任的 PostToolUse Hook，命令為絕對路徑的 relayfinch hook，設置 async 為 true。Hook 預設等待 1920 秒，相容預設 1800 秒任務；顯式 3600 秒任務可能超過等待窗口。在會話根目錄單獨執行 run 或 send，讓 Hook 取得原始 JSON 回執。Hook 根據原生 session_id 和回執等待該任務，普通命令不會補查。Hook 不確認事件、不恢復任務也不喚醒已結束回合。以 Event ID 去重。未啟用或遺漏時用 status、wait 或 collect 無通知收取，避免 GPT 反覆輪詢。
