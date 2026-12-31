# smart-cold-ab

冷启动 A/B 一键验收工具（R3）。用 `-tags smartab` 构建的实验版 mihomo，验证 R2 的
冷启动 HRW 分散在真机上「首选节点分散了」的同时「首拨体验不劣化」。正式版二进制行为不变。

## 构建

```sh
go build -tags "with_gvisor,smartab" -o mihomo-smartab ./
go build -o smart-cold-ab ./tools/smart-cold-ab
```

## 跑实验（真机，一条命令）

```sh
./smart-cold-ab run --bin ./mihomo-smartab --config ./config.yaml \
    --targets targets.txt --out ./ab-report
```

- `targets.txt`：每行一个 `host:port` TCP 目标，`#` 注释；需要 ≥100 个不同目标
  （20 窗 × 每窗 5 个，凑不满 50 有效配对记 INCONCLUSIVE）。
- 实验过程：每窗按 AB/BA（种子平衡）顺序各起一个 mihomo 实例（独立运行目录、
  provider 快照冻结、无历史缓存），向 mixed-port 注入 CONNECT 请求，采集
  实验版二进制写出的 JSONL 决策/首拨/终拨事件，然后自动配对并按预注册判据
  出 `report.md`（已脱敏，节点/目标/组名一律哈希）与 `summary.json`。
- 运行目录与进程在结束后自动清理（`--keep-work` 可保留调试）。

## 判据（采集前冻结）

- 数据有效：50 对不同 TCP 目标、两臂候选序列摘要一致、K≥11、首选=实际首拨一致。
- 分散度：A 的 Top1≥25（基线集中复现）、B 的 Top1≤12、
  B 去重节点 ≥ ⌈0.8·K·(1-(1-1/K)^50)⌉（K=100 时 32）。
- 可靠性：B 首拨失败−A ≤1；A 成 B 败（首拨）≤2 对；A 成 B 败（终拨）=0；
  两臂终成功各 ≥45/50。
- 耗时：配对耗时差 P50 ≤+50ms、P90 ≤+200ms（失败/超时按观察上限 10000ms 计入）。
- 判定：有明确护栏违规 → FAIL；配对不足或基线未复现且无违规 → INCONCLUSIVE；
  全部达标 → PASS。

## 实验开关（仅实验版二进制）

- `SMART_AB_LOG=path`：JSONL 事件输出；不设则实验版行为与正式版完全一致。
- `SMART_AB_HRW=0`：A 臂，关闭 R2 的冷启动 HRW 排序，复现旧版集中行为。
  默认（`1`）为 B 臂，正式行为。
