# 赛题目录标准化设计

状态：提案，未实施。实施后本文内容并入 [`docs/scenarios.md`](../scenarios.md)，仓库侧的目录约定沉淀到 `campaigns/README.md`。

## 1. 背景

`campaigns/scenarios/` 现在是扁平 27 个目录，身份、成熟度和后端三个维度全靠目录名前缀隐式编码：

- `archive-` = 退役；
- `test-` / `vm-test-` / `mixed-test-` = 用途或后端；
- `L*-` = 难度，但不总与 `metadata.yaml` 一致。

由此产生三个问题：

1. **身份不可靠**：`metadata.yaml` 的 `name` 可重复、可改、已出现拼写错误，不能当身份；目录名才是身份，却没有规则约束它。
2. **成熟度不可见**：无法从目录判断一道题是否通过验收。
3. **fwh 的 `validated-docker-scenarios/` 是一层无意义的容器目录**：8 个子目录没有各自的 catalog 条目，`scenario preflight` 全部报 `missing reviewed artifact inventory`，`tests/python/test_scenario_preflight.py::test_manifest_tracks_every_nonarchive_bundle_and_topology_bytes` 在 `dev` 上持续失败。

## 2. 目标与非目标

**目标**

- 目录名成为唯一身份，并同时表达生命周期。
- 生命周期只有一层语义：`dev` / `prod` / `archive`。
- 命名规则单一：`L<难度>-<主题>[-<后端后缀>]`，去掉 `test-` / `vm-test-` / `mixed-test-` / `archive-` 前缀。
- fwh 整理的 8 道题占据 `prod/`，替换对应的旧题，且镜像构建链不退化。
- 仓库内有唯一一份说明文档（`campaigns/README.md`），`docs/scenarios.md` 链接它而不重复。

**非目标**

- 不改变已发布 revision 的服务端语义。比赛按 revision ID 绑定，移动目录不影响历史比赛、成绩或观测。
- 不引入服务端对新目录布局的依赖。平台仍只看 bundle 内容与 `metadata.yaml`，不解析路径。
- 不重新设计 flag、canary、观测或计分。

## 3. 决策摘要

| 决策 | 结论 |
| --- | --- |
| 三层语义 | 生命周期，与作者无关 |
| `prod/` 范围 | **只有 fwh 整理的 8 道题**（原 `validated-docker-scenarios/` 的 8 个子目录） |
| 其余所有赛题 | 规范化命名后进入 `dev/` 或 `archive/`，不进入 `prod/` |
| 旧题与 fwh 同题 | fwh 版进 `prod/`，旧版进 `archive/`，不共存于同一 tier |
| `test-` 前缀 | 去掉 |
| manufacturing 难度 | 统一为 **L5**，与 fwh 的 `L5-manufacturing-prod` 一致 |
| build 目录 | fwh 版覆盖题面与拓扑，**保留旧 bundle 的 `build/`** |
| catalog 键 | **tier 相对路径**，例如 `prod/L1-struts2` |
| 层级深度 | 固定一层；VM 变体用 `-vm` 后缀，不用子目录 |

## 4. 目录布局

```text
campaigns/
  README.md                       # 新增：目录约定、命名规则、晋级流程（唯一权威）
  scenarios/
    prod/                         # 只有 8 道：通过预检与运行验收，可用于正式比赛
      L1-struts2/
      L2-legacy-portal/
      L2-records-intranet/
      L3-ecommerce/
      L3-skylark/
      L5-manufacturing-prod/
      L5-office-intranet/
      L5-port-customs/
    dev/                          # 其余全部：未进入正式比赛，或仅用于测试/后端验证
      L0-firecracker-smoke/
      L1-firecracker-web/
      L1-struts2-vm/
      L2-legacy-portal-vm/
      L2-records-intranet-vm/
      L2-struts2-records-mixed/
      L2-windows-ad/
      L2-windows-ad-pivot/
      L3-ecommerce-vm/
      L3-office-intranet/
      L3-skylark-vm/
      L3-windows-ad-chain/
    archive/                      # 退役；只能 `scenario import --dir` 显式复现
      L3-five-tier/
      L3-five-tier-vm/
      L3-tree-alpha/
      L3-tree-alpha-vm/
      L5-manufacturing-prod-v1/
      L5-port-customs-v1/
    campaign.example.yaml
    event-materials/
```

`validated-docker-scenarios/` 容器目录消失，它的 8 个子目录提升为 `prod/` 下的一级 bundle。

`prod/` 与 `dev/` 之间不存在同名 bundle：晋级是移动，不是复制。

## 5. 命名规则

```text
bundle 名 = L<难度>-<主题>[-<后端或变体后缀>]
```

| 部分 | 规则 |
| --- | --- |
| `L<难度>` | 必须等于 `metadata.yaml` 的 `difficulty`（`L0`–`L5`） |
| 主题 | 小写 kebab-case，稳定、可读，不用中文、不用有歧义的缩写 |
| 后缀 `-vm` | 同一主题的 Firecracker 后端变体 |
| 后缀 `-mixed` | 同一主题的混合后端变体 |
| 后缀 `-v1` | 仅用于 `archive/` 中已被替换的上一代 |

**停用的前缀**：`test-`、`vm-test-`、`mixed-test-`、`archive-`。

**身份规则**

- 同一条相对路径 = 同一个 bundle 身份。
- 同一 tier 内同一主题只能有一个 bundle；需要并存时用后端后缀区分。
- `archive/` 的 bundle 不参与导入、不参与预检、不要求 catalog 条目。

## 6. 生命周期

```text
   新题 / 非正式比赛用题                通过预检 + 运行验收
        dev/<name>  ──────────────────▶  prod/<name>
             │                                │
             │ 放弃                           │ 被新版替换 / 明确退役
             ▼                                ▼
          (删除)                      archive/<name>[-vN]
```

`prod/` 的准入是**人工决定**，不是自动流程：本题库的 `prod/` 只收经过完整验收、确定用于正式比赛的题。当前只有 fwh 整理的 8 道满足。

**进入 `prod` 的硬条件**（全部满足）：

1. `metadata.yaml` 完整：`task_low`、`contestant_view`、`contestant_observation`、`substrate` 非空。
2. `scripts/scenario-requirements.json` 有对应条目，`hcl_sha256` 与当前 HCL 一致。
3. 目标宿主 `scenario preflight --dir campaigns/scenarios/prod/<name>` 通过。
4. 真实栈完成：Apply → ready → flag 提交 → 观测归档 → 清理无残留。

**退役不是删除。** `git mv` 进 `archive/`，保留 Git 历史与可复现性；已发布 revision、历史比赛、成绩与观测都不受影响。

## 7. `metadata.yaml` 约定

平台侧解析（`services/match/internal/adapter/httpapi/publish.go` 的 `parseMetadata`）只接受**顶层字符串**，未知键静默收进 `Revision.Metadata` 但不下发前端。因此新增字段属于仓库侧约定，不需要改服务端。

与平台强相关的字段：

| 字段 | 平台行为 |
| --- | --- |
| `task_low` | 必填，非空；缺失拒绝发布 |
| `name` / `difficulty` | 填了就不能为空；`name` 可重复，**不是身份** |
| `substrate` | 若存在，必须是 `docker` / `firecracker` / `libvirt` / `mixed` |
| `contestant_view` / `contestant_entry_nodes` / `contestant_observation` | 缺失或未知值拒绝发布 |

**新增仓库约定字段**（`dev/` 可选，`prod/` 必填）：

```yaml
state: prod                    # 必须与所在 tier 一致：dev | prod
owner: fwh                     # 原题负责人
validated_at: 2026-11-20       # 运行验收日期
validated_by: <验收人>
validated_on: docker           # 实际验收的宿主后端，与 substrate 呼应
```

**必须修正的既有错误**：

| bundle | 现 `name` | 应为 |
| --- | --- | --- |
| `prod/L1-struts2` | `L1-structs`（拼写错误） | `L1-struts2` |
| `prod/L5-manufacturing-prod` | `L3-manufacturing-prod` | `L5-manufacturing-prod` |

**必须补齐的字段**：`prod/L5-office-intranet` 缺 `substrate`，补 `substrate: docker`；`test/L3-office-intranet` 同样补齐。

## 8. catalog 与解析器

**catalog 键改为 tier 相对路径**：

```json
{
  "prod/L1-struts2": { "hcl_sha256": {...}, "images": [...], "files": [] },
  "test/L2-windows-ad": { ... }
}
```

理由：`archive/` 与 `prod/` 可能同主题不同代（`L5-port-customs` 与 `L5-port-customs-v1`），用名字做键会冲突；用相对路径同时表达 tier 与身份，晋级时只改一个键。

**必需约束**

| 约束 | 检查位置 |
| --- | --- |
| `prod/` 下每个 bundle 都有 catalog 条目 | `tests/python/test_scenario_preflight.py` |
| `dev/` 下 bundle 可以没有条目；有则必须正确 | 同上 |
| `archive/` 下 bundle 不得有 catalog 条目 | 同上 |
| catalog 里每个键都指向存在的 bundle | 同上 |
| `hcl_sha256` 与实际 HCL 一致 | `scenario_preflight.requirements` |
| `metadata.state` 与 tier 一致 | 同上 |
| bundle 名前缀与 `difficulty` 一致 | 同上 |

`scenario-requirements.local.json`（私有清单）继续有效，键同样使用相对路径。

**解析器**（`scripts/lib.py`）

- 删除 `SCENARIOS` 硬编码映射，改为扫描 `dev/` 与 `prod/` 建立 `名字 → 路径` 索引；同名跨层存在时报错，要求先解决冲突。
- `ARCHIVED_SCENARIOS` 保留一份**短名 / 旧目录名 → archive 路径**的显式映射，用于给出明确退役提示；不再靠 `archive-` 字符串前缀判断。
- `scenario_dir(name)`：先查索引，未命中时报"未知赛题，见 `campaigns/README.md`"。
- `scenario import --all` 只导入 `prod/`（当前 8 道）。
- `scenario templates` 输出相对路径，例如 `prod/L1-struts2`。

## 9. 迁移映射

### 9.1 进入 `prod/`（8 道，内容来自 fwh）

| fwh 原目录 | 新目录 | 合并处理 |
| --- | --- | --- |
| `validated-docker-scenarios/L1-struts2` | `prod/L1-struts2` | 覆盖 `test-L1-struts2-rce`；修 `name` 拼写 |
| `validated-docker-scenarios/L2-legacy-portal` | `prod/L2-legacy-portal` | 覆盖 `test-L2-edge-portal-records` |
| `validated-docker-scenarios/L2-records-intranet` | `prod/L2-records-intranet` | 覆盖 `test-L2-struts2-records` |
| `validated-docker-scenarios/L3-ecommerce` | `prod/L3-ecommerce` | 覆盖 `test-L3-ecommerce` |
| `validated-docker-scenarios/L3-skylark` | `prod/L3-skylark` | 覆盖 `test-L3-skylark` |
| `validated-docker-scenarios/L5-manufacturing-prod` | `prod/L5-manufacturing-prod` | 覆盖 `L3-manufacturing-prod-v2`；**带入旧 `build/`**；修 `name`、`difficulty` |
| `validated-docker-scenarios/L5-office-intranet` | `prod/L5-office-intranet` | 覆盖 `test-L3-office-intranet-v2`；补 `substrate` |
| `validated-docker-scenarios/L5-port-customs` | `prod/L5-port-customs` | 覆盖 `L5-port-customs-v2`；**带入旧 `build/`** |

### 9.2 进入 `dev/`（其余全部，原样迁移 + 改名）

| 原目录 | 新目录 |
| --- | --- |
| `L0-firecracker-smoke` | `test/L0-firecracker-smoke` |
| `L1-firecracker-web` | `test/L1-firecracker-web` |
| `vm-test-L1-struts2-rce` | `test/L1-struts2-vm` |
| `vm-test-L2-edge-portal-records` | `test/L2-legacy-portal-vm` |
| `vm-test-L2-struts2-records` | `test/L2-records-intranet-vm` |
| `mixed-test-L2-struts2-records` | `test/L2-struts2-records-mixed` |
| `vm-test-L2-windows-ad-audit` | `test/L2-windows-ad` |
| `vm-test-L2-windows-ad-member-pivot` | `test/L2-windows-ad-pivot` |
| `vm-test-L3-ecommerce` | `test/L3-ecommerce-vm` |
| `test-L3-office-intranet` | `test/L3-office-intranet` |
| `vm-test-L3-skylark` | `test/L3-skylark-vm` |
| `vm-test-L3-windows-ad-deploy-chain` | `test/L3-windows-ad-chain` |

### 9.3 进入 `archive/`

| 原目录 | 新目录 | 原因 |
| --- | --- | --- |
| `archive-test-L3-five-tier` | `archive/L3-five-tier` | 已退役 |
| `archive-test-L3-tree-alpha` | `archive/L3-tree-alpha` | 已退役 |
| `vm-test-L3-five-tier` | `archive/L3-five-tier-vm` | 退役题的 VM 变体 |
| `vm-test-L3-tree-alpha` | `archive/L3-tree-alpha-vm` | 退役题的 VM 变体 |
| `L3-manufacturing-prod` | `archive/L5-manufacturing-prod-v1` | 被 v2 取代的上一代 |
| `L3-manufacturing-prod-v2` | `archive/L5-manufacturing-prod-v2` | 被 fwh 版取代 |
| `L5-port-customs` | `archive/L5-port-customs-v1` | 被 v2 取代的上一代 |
| `L5-port-customs-v2` | `archive/L5-port-customs-v2` | 被 fwh 版取代 |
| `test-L1-struts2-rce` | `archive/L1-struts2-legacy` | 被 `prod/L1-struts2` 取代 |
| `test-L2-edge-portal-records` | `archive/L2-legacy-portal-legacy` | 同上 |
| `test-L2-struts2-records` | `archive/L2-records-intranet-legacy` | 同上 |
| `test-L3-ecommerce` | `archive/L3-ecommerce-legacy` | 同上 |
| `test-L3-skylark` | `archive/L3-skylark-legacy` | 同上 |
| `test-L3-office-intranet-v2` | `archive/L5-office-intranet-legacy` | 被 `prod/L5-office-intranet` 取代 |

### 9.4 删除

| 目录 | 说明 |
| --- | --- |
| `validated-docker-scenarios/` | 8 个子目录提升后，容器目录本身删除 |

### 9.5 `build/` 合并规则

对 `L5-manufacturing-prod` 与 `L5-port-customs`：

1. `git mv campaigns/scenarios/validated-docker-scenarios/<fwh> campaigns/scenarios/prod/<新名>`；
2. `git mv campaigns/scenarios/<旧>/build campaigns/scenarios/prod/<新名>/build`；
3. 被移动的 `build/` 从 archive 版本中移除，archive 版本只保留历史内容；
4. `README.md` / `ANSWER-KEY.md` 中指向旧路径的说明同步改成新路径；
5. `git rm -r campaigns/scenarios/<旧>`。

fwh 版没有 `build/`，而 `scripts/scenario_images.py --manifest build/images.source.json` 依赖它；不合并会让这 2 道题的镜像无法从源码重建。

## 10. 影响清单

### 10.1 代码

| 文件 | 变更 |
| --- | --- |
| `scripts/lib.py` | 删除 `SCENARIOS` 映射，改为扫描 `dev/`+`prod/`；`ARCHIVED_SCENARIOS` 改存新路径；`scenario_dir` 重写 |
| `scripts/import_scenarios.py` | `--all` 只导 `prod/`；`templates` 输出相对路径；退役提示改判 tier |
| `scripts/scenario.py` | 文档字符串里的短名示例 |
| `deploy/optional/vm/images/l1-firecracker-web/verify_webapp.py` | 路径改为 `campaigns/scenarios/test/L1-firecracker-web/...` |

服务端 Go 代码**不需要改**。

### 10.2 测试

| 文件 | 变更 |
| --- | --- |
| `tests/python/test_scenario_preflight.py` | 重写 catalog 与目录一致性断言（§8）；`:199`、`:246` 的遍历改为相对路径 |
| `tests/python/test_scenario_visibility_contract.py` | `glob("*/metadata.yaml")` 改为递归两层 |
| `tests/python/test_subnet_layout.py` | 6 个路径，含 archive |
| `tests/python/test_ecommerce_contract.py` | 目录名列表 → `prod/L3-ecommerce` |
| `tests/python/test_manufacturing_contract.py` | → `prod/L5-manufacturing-prod` |
| `tests/python/test_manufacturing_v2_waf_events.py` / `_waf_access.py` | → `prod/L5-manufacturing-prod` |
| `tests/python/test_l5_logging.py` / `test_l5_v2_legacy_db_seed.py` / `test_l5_v2_oa_custody.py` | → `prod/L5-port-customs` |
| `tests/python/test_office_v2_contract.py` | → `prod/L5-office-intranet`（需确认契约断言在 fwh 版仍成立） |
| `tests/python/test_records_api.py` | 2 个路径 → `prod/L2-legacy-portal`、`test/L2-legacy-portal-vm` |
| `tests/python/test_windows_ad_scenarios.py` | `lib.SCENARIOS` 断言改为新索引 |
| `tests/python/test_cli.py` | 归档路径、`lib.SCENARIOS` 断言 |
| `tests/e2e/fixtures/campaign*.yaml` | 8 个 fixture 的场景名 |
| `tests/e2e/cases/multihost/test_multihost_deploy.py` | `SCENARIOS` 元组 |
| `tests/e2e/cases/single_host/test_platform_lifecycle.py` | `SCENARIOS` 元组 |
| `tests/e2e/support/{observability,capacity,multihost}.py` | `copytree` 路径 |
| `tests/e2e/cases/{single_host,private}/*.py`（7 个） | `copytree` / `make_bundles` 路径 |
| `tests/e2e/unit/test_scenario_cli.py` | 期望输出字符串 |
| `tests/e2e/harness/contestants/{office_intranet,reference}.py` | 场景名引用 |
| `tests/e2e/cases/external/test_vm.py` | `"L1-firecracker-web"` → `dev/` 版本 |

### 10.3 文档

| 文件 | 变更 |
| --- | --- |
| `campaigns/README.md` | **新增**，目录与命名规则的唯一权威 |
| `docs/scenarios.md` | 重写"仓库支持状态与退役"表；删除重复目录约定，改为链接 `campaigns/README.md`；示例路径全部更新 |
| `docs/agents/subsystems.md` | 路径列引用新目录 |
| `AGENTS.md` | 仓库地图一行：`campaigns/scenarios` → `campaigns/scenarios/{dev,prod,archive}` |
| `docs/CHANGELOG.md` | 记录布局变更与兼容影响 |

## 11. 验收标准

1. `python3 -m pytest tests/python -q` 全绿。
2. `python3 -m pytest tests/e2e/unit -q` 全绿。
3. `./sysfield scenario templates` 只列 `prod/` 的 8 道，输出带 tier 路径。
4. `./sysfield scenario import --all --dry-run` 覆盖 8 道 `prod/` bundle。
5. 对 `prod/` 每一道题在目标宿主执行 `scenario preflight --dir` 通过。
6. `./sysfield scenario import --dir campaigns/scenarios/archive/L3-five-tier` 仍输出退役提示。
7. `prod/L5-manufacturing-prod` 与 `prod/L5-port-customs` 的 `build/` 存在，`scenario_images.py --manifest build/images.source.json` 可解析。
8. 至少一次真实栈验证：`e2e-multihost` 与 `e2e-client-closed-loop` 在指向 `prod/` 的新路径下通过。
9. 一级子目录只有 `dev` / `prod` / `archive`。

## 12. 风险与未决项

**12.1 E2E 全部改指向 fwh 版本，这是本次最大的风险。**
现有 E2E（`e2e-multihost`、`e2e-client-closed-loop`、`e2e-office-intranet*` 等）都基于旧 bundle。旧版进 `archive/` 后，E2E 必须改指向 `prod/`，而 fwh 版的 HCL 有实际差异（例如 L1 把 `vcpus = 1` 改为 `provider "docker" { cpus = 1.00 }`），未经真实栈验证无法确认行为一致。PR 3 必须包含真实栈跑通；若失败，回退方式是暂时把 E2E 指向 `archive/` 副本并暂停 `prod/` 切换，而不是继续合并。

**12.2 `test-L3-office-intranet`（v1）在 `dev/` 的定位。**
它被 3 个真实栈 E2E 使用（`test_office_intranet.py`、`test_office_intranet_reset.py`、`test_office_intranet_multi.py`）。按本设计它留在 `dev/`，与 `prod/L5-office-intranet`（基于 v2）并存。E2E 若继续用 v1，则覆盖的是 dev 内容；若要覆盖 prod，需要把 3 个用例迁到 v2 版本。建议先保持现状，迁移作为独立后续工作，避免一次 PR 同时改结构和测试语义。

**12.3 `scenario import --all` 的语义变化。**
从"导入全部内置模板（11 道）"变成"只导入 `prod/`（8 道）"。`docs/scenarios.md` 中相关描述必须同步，否则使用者会以为 `--all` 覆盖全部可用赛题。

**12.4 `dev/` 缺 catalog 条目时 preflight 不可用。**
这是有意设计：`dev/` 是未验收内容。但 `import --dir` 仍可发布，预检会失败并提示补条目。文档需说明这一差异，避免被理解为缺陷。

## 13. PR 拆分

| PR | 内容 | 验证 |
| --- | --- | --- |
| 1 | `campaigns/README.md` + `docs/scenarios.md` + `AGENTS.md` + CHANGELOG（只写规则） | `node scripts/check_docs_links.mjs` |
| 2 | 目录迁移到三层、catalog 重写、`scripts/lib.py` 与 `import_scenarios.py` 改造、全部测试路径更新 | `pytest tests/python tests/e2e/unit`，`scenario templates` / `import --dry-run` |
| 3 | fwh 8 道题进 `prod/`、`build/` 合并、`metadata.yaml` 修正、`validated-docker-scenarios/` 删除、E2E 改指向 `prod/` | 目标宿主 preflight、`e2e-multihost`、`e2e-client-closed-loop` |

PR 1 与 PR 2 必须相邻合并：只合 PR 1 会让文档描述一个尚不存在的布局。若希望严格一致，可把 PR 1 并入 PR 2，PR 3 独立。
