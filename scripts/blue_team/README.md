# 蓝队评分桥

本目录是 B 榜扣分的评分器，读取[独立告警服务](../../docs/concepts/detection.md)的告警，按 v2 策略折算赛题级扣分比例，经 `POST /v1/scoring-adjustments` 发布。契约、档位和失败语义见[蓝队告警扣分与 B 榜同步](../../docs/reference/blue-team-penalty-contract.md)。

| 文件 | 作用 |
| --- | --- |
| `alert-scoring-policy.v2.json` | v2 扣分策略：类别档位、业务合计 35%、总计 60% |
| `detection_policy.py` | 去重、按类别计数、按档位和上限折算比例，只接受 v2 策略 |
| `detection_bscore.py` | 周期读取平台目标和检测告警，逐目标核算并发布 |

部署、服务身份与凭据见 [deploy/detector](../../deploy/detector/README.md)。评分器用一张比赛级服务凭据读写平台，`BSCORE_MODE=preview|publish` 控制是否发布。改策略先改 `alert-scoring-policy.v2.json`，并同步契约文档，`tests/python/test_penalty_doc_matches_policy.py` 会在两者不一致时失败。

不再提供按 Flag 归因的账本、`penalty_worker` 和 `platform_publisher`，它们已下线且不保持兼容。
