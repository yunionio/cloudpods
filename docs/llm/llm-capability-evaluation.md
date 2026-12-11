# LLM 能力评测集成设计（EvalScope / OpenCompass）

本文回答两个问题：**这类评测的原理是什么**，以及**在 onecloud 现有 `pkg/llm` 体系里该怎么落地**。

结论先行：

1. 能力评测（accuracy）与现有 `pkg/llm/benchmark` 的性能评测（throughput/TTFT）是**两条正交链路**，共用 runner pod 编排，但**不能共用状态机与产物语义**。
2. 判分逻辑**不要在 Go 里重写**。EvalScope / OpenCompass 的价值 90% 在数据集适配器 + 答案抽取 + 判分器这三件套，重写等于放弃它们的可比性。Go 侧只做**编排 + 产物解析 + 入库 + 展示**。
3. CompassRank 榜单**没有公开 REST API**（前端是 SPA，静态资源在 CDN）。榜单的正确用法是**离线快照 → 对标参照系**，而不是实时代理。
4. 自研的 `bench.EvaluateDataset`（exact-match）**保留但不扩展**——它已覆盖"回归 smoke"场景；标准 benchmark 一律走 Python 评测器。

---

## 1. 性能评测 vs 能力评测

| 维度 | 性能评测（现状） | 能力评测（要加的） |
|---|---|---|
| 问的问题 | 这个部署**跑得多快** | 这个模型**答得多准** |
| 被测对象 | 部署（deployment / endpoint） | 模型（权重 / model id） |
| 输入 | synthetic prompt 或 JSONL | 官方 benchmark 题库 |
| 关键变量 | 并发、请求速率、SLO | few-shot、prompt 模板、temperature、seed |
| 判分 | 无（只看统计量） | 抽取 + 规则/数值/代码执行/LLM 裁判 |
| 产物 | `benchmarks.csv` / `benchmarks.json` | `reports/*.json` + `predictions/*.jsonl` + `reviews/*.jsonl` |
| 结果可缓存 | 无意义 | **可以**（同 seed + 同配置可复用预测） |
| 是否消耗 GPU | 是（压满） | 几乎不占（瓶颈在服务侧吞吐） |
| 一次耗时 | 分钟级 | 十分钟～小时级（MMLU-Pro/GPQA 全量） |
| 失败模式 | 超时、错误率 | **抽取失败静默记 0 分**（见 §2.3） |

现有代码事实（避免误判为"已有能力评测"）：

- [`BuildGuideLLMSpec`](../../pkg/llm/benchmark/guidellm.go) 生成的是 GuideLLM 压测 spec，纯性能语义。
- [`EvaluateDataset`](../../pkg/llm/benchmark/evaluation.go) 做的是 prompt 归一化后 SHA256 索引匹配 + 数值/文本 exact-match，产出 `LLMBenchmarkDatasetEvaluation{Correct,Incorrect,Unscored,Accuracy}`。
- 它是 **exact-match**：不做选项抽取、不做 few-shot、不做数学答案归一化、不做代码执行。GSM8K 这类"答案是 `#### 1800`"或"boxed 包裹"的数据集用它跑会**接近全错**。

结论：把它定位为 **smoke/regression 工具**，不要试图演进成 benchmark 框架。

---

## 2. 评测原理

### 2.1 统一五阶段流水线

两个框架同构（EvalScope 的 `TaskConfig` ↔ OpenCompass 的 eval task config）：

```
① Dataset 装载    load_dataset → Sample{input, target, choices, tools, metadata}
                  few_shot_num / subset_split / prompt 格式化
                        ↓
② Inference      model.generate(prompt)   ← 唯一"花钱"的阶段，结果可缓存
                  并发 eval_batch_size / --max-num-workers，重试 retries
                        ↓
③ Extract        extracted = extractor(raw_response)
                  regex / 选项字母匹配 / last-letter / CoT 标记词
                        ↓
④ Score          metric(value) 或 LLM judge → SampleScore{value, extracted_prediction, ...}
                  规则判分 或 裁判模型判分；可 multi-dim
                        ↓
⑤ Aggregate      per-subset → per-dataset → per-category → composite
                  num / correct / score / CI
```

关键：`predictions/`（②的产物）与 `reviews/`（③④的产物）**分离**。所以"抽取或判分有 bug"**不需要重新请求模型**，改配置重跑③④即可（EvalScope 对应 `--rerun-review`；OpenCompass 对应 `--mode all` 复用 prediction 缓存）。集成时应把这两层分开存，收益极大。

### 2.2 两种判分范式：PPL vs GEN

| | PPL（perplexity） | GEN（generation） |
|---|---|---|
| 做法 | 让模型对 4 个选项续写，取 `logprob` 最大者 | 让模型自由作答，再用规则抽选项 |
| 依赖 | 需要 `/v1/completions` 的 `logprobs` | 只需 chat 接口 |
| 优点 | 无抽取误差、无格式遵循问题、无 CoT 干扰 | 贴近真实用法；推理模型唯一选择 |
| 缺点 | 与真实使用形态脱节；thinking 模型无法用；logprobs 受截断/tokenizer 影响 | 抽取失败率高；受 prompt 措辞影响明显 |
| 适用 | base model、选择题、短答案 | instruct / reasoning 模型、主观题、开放式 |

OpenCompass 用 `ablations.use_ppl_mode` 与 `ablations.pat` 切换（部分数据集如 GPQA 定义了 `ppl_patterns`）；EvalScope native 后端以 GEN + extractor 为主。**对 vLLM/SGLang 部署的 instruct 模型，统一走 GEN**，除非明确要评 base model。

### 2.3 答案抽取（集成的头号坑）

抽取是"模型能力"与"评测器 bug"的分界线，也是最容易把分数压低而不自知的地方。

**实测复现**（EvalScope 1.15.1，本地 stub OpenAI 服务，4 题 general_mcq，其中 2 题标准答案为 `B`）：

| stub 返回内容 | `extracted_prediction` | Correct | Score |
|---|---|---|---|
| `The answer is B.` | `""`（抽取失败） | 0 / 4 | **0%** |
| `答案：B` | `B` | 2 / 4 | **50%** |

模型输出**完全等价**，分数从 50% 掉到 0%。原因：`general_mcq` 默认用 `MultipleChoiceTemplate.CHINESE_SINGLE_ANSWER_TEMPLATE`，模板强制要求 `答案：[LETTER]`，而抽取器不认英文表述。

因此落地时必须：

1. **`extracted_prediction` 为空必须进指标**，作为 `extraction_failure_rate` 暴露到 UI。这是判分质量的可观测信号，不是噪音。
2. `sample_score.status != 'success'` 的样本单独归类，**不计入分母**（对齐 OpenCompass 的"判分失败样本从分母移除"策略），否则分数被系统性低估。
3. 提供 `extraction_policy` 覆盖位：可换 prompt 模板（`use_cot`、英文模板）、换抽取器、加 fallback 正则。
4. 数值/数学题必须走归一化比较（sympy / `math_verify`），不能字符串比较——现有 Go 实现的 `big.Rat` 比较够用但只覆盖纯数字。

### 2.4 few-shot 与 prompt 模板：可比性的来源

同一模型同一题库，few-shot 从 0 改到 5 可能差十几个百分点。

- 官方为每个数据集钉死 `few_shot_num`（例：MMLU=5、MMLU-Pro=0、GPQA-Diamond=0、ARC-c=0、GSM8K=8、DROP=3），取自 `opencompass/configs/datasets/*/*_gen_*.py`。
- 题量大时官方普遍降到 **0-shot**（MMLU-Pro、BBH、GPQA、HLE、AIME 全 0-shot），且**不注入 CoT 指令**，避免污染 reasoning 模型的原生思维链。
- few-shot 取自 `train_split`（常为 `dev`），`example_num` 单独控制；评测集本身**不暴露答案**给 few-shot。

**设计含义**：平台必须把 `{few_shot_num, prompt_template, eval_version, seed, generation_config}` 作为**快照存库**并在 UI 展示，否则两次任务分数不可比，且无法与官方榜单对齐。`eval_version` 是官方用来标识口径的字段，直接透传。

### 2.5 客观题 vs 主观题（LLM-as-judge）

| | 客观题 objective | 主观题 subjective |
|---|---|---|
| 判分 | 规则：choice/regex/numerical/boxed/sympy/代码执行 | 裁判模型给分（rubric / pairwise / single） |
| 成本 | 无额外推理 | 每条 1～N 次裁判调用（pairwise 需正反对调 → 2 次） |
| 一致性 | 确定性 | **不稳定**，受裁判模型、顺序、position bias 影响 |
| 代表 | MMLU、GSM8K、HumanEval | AlignBench、CompassBench、MT-Bench、AlpacaEval |

裁判默认（OpenCompass `subjective/run_subjective.py`）：`eval_model='gpt-4'`、`temperature=0`、`max_out_len=8192`。官方明确提示可换本地模型裁判（Qwen2-72B-Instruct）[来源](https://github.com/open-compass/opencompass/blob/main/opencompass/tasks/subjective_eval.py)。

**平台侧必须处理的三件事**：

1. **裁判模型供给**：裁判是另一个模型服务。复用 `pkg/aiproxy` 做裁判路由与配额，而不是把第三方 key 写进任务。
2. **裁判成本可见**：任务详情要显示 judge 调用次数与 token 消耗。
3. **裁判偏差**：pairwise 做正反对调取平均；记录 judge model id + prompt 版本；同一对比任务锁定同一裁判。

### 2.6 采样指标：pass@k / avg@k / maj@k / CI

- `--repeats N`（EvalScope）/ `n=N`（OpenCompass `eval_batch_size`+`aggregation`）把同一条目重复 N 次，产出 `pass@k`（至少一次对）、`avg@k`（平均）、`maj@k`（多数投票）。
- 代码题用 `pass@1` / `pass@k`；数学题用 `acc(maj@k)`。
- 数学/难题应报 **95% CI**（官方 `eval_v11` 起为部分数据集提供 CI）。UI 上只显示点估计会诱导用户对 ±3 分的差异做决策——**要显示区间**。

### 2.7 能力维度聚合（CompassRank 口径）

官方榜单 6 大一级能力：**examination / language / understanding / reasoning / knowledge / safety**，二级如 `math`、`code`，三级为具体数据集。

官方公开的聚合口径（`opencompass/utils/run.py` 的 `collect_results`）：

```
score = raw_acc / 100 * 10          # 官方明确注释：将百分制转 10 分制
code = pass@1
multi_dimension 数据集取主指标（如 DROP 取 'f1'）
```

归一化到 0–100：`(raw - min) / (max - min) * 100`，min/max 由同表候选集内极值决定（[来源](https://github.com/open-compass/opencompass/blob/main/opencompass/utils/run.py)）。

**未公开部分（重要）**：官方**未公开**一级/二级能力总分的数据集权重、是否按题量加权、类别分→总分的权重。`leaderboard_config.yaml` 里的 `weight` 只用于**同一数据集内多子集（如 `mmlu_arts`）聚合**，不是能力维度权重。

**设计含义**：**不要伪造"总分"**。平台展示用"雷达图 + 分维度独立分 + 归一化方法说明 + 数据来源（官方快照/自测/社区复现）"三件套。若产品要总分，必须由平台自己定义并公示权重表（可借 EvalScope 的 Index/Schema 机制，见 §3.2.6），并明确标注"非官方总分"。

### 2.8 可复现性与数据污染

- 固定 `seed`、`temperature=0`、`top_p`、`max_tokens`、`repetition_penalty`、`stop`；**改任一项都会改变抽取成功率进而改变分数**。
- 官方对主观题/数学用 `temperature=1.0 + n`（pass@1 用 0）；ChatGPT 类 API 用 `n` + `temperature=1`。
- 官方榜单提供 **control set** 对照组以辅助判断数据泄漏（[CompassRank 提交指南](https://hub.opencompass.org.cn/home)）。
- 已知坑：重复采样会放大重复退化，官方为 MMLU-Redux / AIME / HMMT 设 `repetition_penalty=1.05`。

---

## 3. 两个平台分别怎么接

### 3.1 OpenCompass / CompassRank

#### 3.1.1 框架侧（可选后端）

配置三要素 model / dataset / evaluator：

```python
from opencompass.models import OpenAIChatTemplate
from opencompass.partitioners import NaivePartitioner
from opencompass.runners import LocalRunner
from opencompass.tasks import OpenICLInfEvalTask

models = [dict(
    type=OpenAIChatTemplate,
    abbr='qwen3-32b-vllm',
    path='qwen3-32b',
    openai_api_base='http://10.0.0.5:8000/v1/chat/completions',
    key='EMPTY',
    max_out_len=2048, max_seq_len=32768, batch_size=8,
    generation_kwargs={'temperature': 0},
    retry=3,
)]

# datasets 由 --datasets 指定，或用 eval_cfg 覆盖 few_shot_num / eval_batch_size
```

```bash
opencompass --models my_model -d mmlu_pro gsm8k --work-dir outputs \
  --max-num-workers 8 --debug
```

- `--models` 的 `-d` 参数会**自动补 `_gen` 后缀**（GEN 范式）。
- 输出：`outputs/<时间戳>/predictions/`、`results/`、`summary/summary.{csv,xlsx,md}`。
- 复用预测：`--mode all`。
- 版本：v0.x 的 `datasets/` 扁平布局在 **v1.0.0 重构为 `configs/datasets/<category>/<suite>/`**，旧 `mmlu_*` 扁平路径已失效——**必须锁版本**。

#### 3.1.2 榜单侧（CompassRank）

- 前端 SPA，数据来自 CDN：`https://cdn.opencompass.org.cn/assets/`（含 `llm-datasets.json` 数据集元信息、`large-language-dataset-data.json`（gzip）题库介绍、`opencompass-header.json`）。
- 站内 `/api/v1/rank/listModelRankings`、`/api/v1/onlineeval/*`、`/gw/oconlineeval/*` 属于**登录态/在线评测**接口，未公开鉴权方式，**不适合作为服务端集成依赖**。
- 提交流程：在 [hub.opencompass.org.cn](https://hub.opencompass.org.cn/home) 注册模型（**名称须与 ModelScope/HF 一致**）→ 填 ModelScope/HF 链接或自部署推理 URL → 选榜单 + control set → 按邮件指引补充信息。

**推荐集成方式**：`LLMLeaderboardSnapshot` 表 + 定时任务，按季度抓取 CDN 快照（数据集元信息 + 榜单分数）入库，作为对标基线。**不依赖未公开接口**，并在 UI 标注快照时间与"官方/自测/社区复现"来源徽标。

### 3.2 EvalScope（推荐主评测器）

**实测环境**：`evalscope==1.15.1`（PyPI，`requires-python >=3.11`，共 66 个 release）。Docker Hub 上 `modelscope/evalscope` **不存在**（官方镜像文档未明确，需自建镜像）。

#### 3.2.1 安装与运行

```bash
pip install "evalscope[service]"
```

评测一个 OpenAI 兼容端点（**本仓库实测可用**）：

```bash
evalscope eval \
  --model qwen3-32b --model-id qwen3-32b \
  --api-url http://10.0.0.5:8000/v1/chat/completions \
  --api-key EMPTY \
  --datasets general_mcq \
  --dataset-args '{"general_mcq": {"local_path": "/data/benchmark-packages/mcq.jsonl"}}' \
  --eval-batch-size 32 \
  --generation-config '{"temperature":0,"max_tokens":2048,"timeout":600}' \
  --seed 42 --repeats 1 --ignore-errors \
  --work-dir /workdir/eval
```

调试用 `--limit 5`（每个 subset 只跑 5 条）+ `--dry-run`。

#### 3.2.2 关键参数与可复现性影响

| 参数 | 作用 | 可复现性影响 |
|---|---|---|
| `--seed` | 随机种子 | 影响 few-shot 采样与 k-metrics |
| `--generation-config` | **JSON 字符串或 JSON 文件路径**；内含 `temperature`/`top_p`/`n`/`max_tokens`/`timeout`/`stream`/`repetition_penalty` | **直接影响分数**；必须入库快照 |
| `--repeats` | 条目重复次数，产 k-metrics | 配合 `--seed` 决定 `pass@k`/`avg@k` |
| `--eval-batch-size` | 并发（默认 1，部分后端 8） | 不改分数，改吞吐与超时率 |
| `--limit` | 每 subset 样本上限 | **改分数**，仅用于冒烟 |
| `--dataset-args` | 按数据集覆盖 `few_shot_num`/`prompt_template`/`extra_params`/`local_path` | **直接影响分数** |
| `--use-cache` | 复用上次 work-dir 的预测 | 配 `--rerun-review` 可只重跑判分 |
| `--ignore-errors` | 单条失败不终止 | 影响分母，须与 `status` 统计配合 |
| `--timeout` / `--stream` | **已弃用**，改用 `--generation-config` | 2.0 将移除 |
| `--work-dir` / `--no-timestamp` | 产物根目录 / 去掉时间戳子目录 | 控制产物布局 |
| `--judge` | 裁判配置（**JSON 对象**；`--judge-strategy`、`--judge-model-args` 已弃用） | 主观题必需 |
| `--sandbox` | 统一沙箱 JSON，如 `'{"enabled":true,"engine":"docker"}'` | 代码/Agent 评测必需 |

#### 3.2.3 产物结构（实测）

```
outputs/<YYYYMMDD_HHMMSS>/
├── configs/task_config.yaml              # 完整任务配置 → 复现凭据
├── logs/eval_log.log
├── predictions/<model_id>/<dataset>_<subset>.jsonl   # 原始输出（可缓存）
├── reviews/<model_id>/<dataset>_<subset>.jsonl       # 逐题判分明细
├── reports/<model_id>/<dataset>.json                  # 聚合报告
└── reports/report.html                                # 自包含 HTML
```

`reports/<model>/<dataset>.json` 关键字段（实测 `schema_version: 2`）：`name`、`dataset_name`、`dataset_pretty_name`、`dataset_description`、`model_name`、`score`、`metrics[0].name/.num/.subset`、`metrics[0].score`、`metrics[0].metrics[].name/.value/.macro_score`。

`reviews/*.jsonl` 每行含 `target`、`messages`、`sample_score.score{value, status, extracted_prediction, prediction, explanation, main_score_name}`、`sample_id`、`group_id`。**`extracted_prediction` 是排障第一现场，必须入库。**

#### 3.2.4 服务化 REST API（实测 1.15.1，比公开文档更全）

```bash
evalscope service --host 0.0.0.0 --port 9000 --outputs /workdir/eval
```

| Blueprint | 前缀 | 路由 |
|---|---|---|
| `bp_eval` | `/api/v1/eval` | `POST /invoke`、`POST /stop`、`POST /resume/invoke`、`GET /progress`、`GET /report`、`GET /log`、`GET /benchmarks` |
| `bp_perf` | `/api/v1/perf` | `invoke`、`stop`、`report`、`log`、`progress`、`list`、`detail`、`chart`、`compare/chart`、`runs`、`requests`、`history/report`、`DELETE /run` |
| `bp_reports` | `/api/v1/reports` | `GET ''`、`GET /media/file`、`DELETE\|GET /runs/<run_id>/models/<model_id>`、`GET .../table`、`GET .../predictions`、`GET\|POST .../diagnosis`、`GET .../diagnosis/samples`、`GET .../analysis` |
| `bp_tasks` | `/api/v1/tasks` | `GET /<task_id>`、`GET /active` |

鉴权：**无任何鉴权**。`--debug` 启用 reloader。因此**只能同 Pod 内 `127.0.0.1` 访问**，绝不暴露到业务网络。

注意：`/api/v1/perf/*` 与现有 GuideLLM 链路在语义上重叠，**不要用它替换 GuideLLM**——保持性能链路单一，避免两套吞吐口径。

#### 3.2.5 自定义数据集

`general_mcq` 字段（源码 `benchmarks/general_mcq/general_mcq_adapter.py` 实测）：

```jsonl
{"id":"q1","question":"1+1=?","A":"1","B":"2","C":"3","D":"4","answer":"B"}
```

- 选项字段名即大写字母 `A`..`J`（2–10 个）；`answer` 为字母（多选须为 list）。
- 映射：`Sample(input=record['question'], choices=[A..], target=answer, metadata={'id':...})`。
- 多正确项：`extra_params.multiple_correct=true`（切 `multi_choice_acc` 集合打分）；CoT 模板：`extra_params.use_cot=true`。
- 本地文件：`--dataset-args '{"general_mcq":{"local_path":"/abs/path.jsonl"}}'`，`local_path` **直接替换 `dataset_id`**（`api/benchmark/meta.py:358`）。
- `general_qa` 用于开放问答（`question`/`answer`），可挂 LLM judge。

注册新 benchmark 的骨架：

```python
from evalscope.api.benchmark import BenchmarkMeta, MultiChoiceAdapter
from evalscope.api.dataset import Sample
from evalscope.api.registry import register_benchmark

@register_benchmark(BenchmarkMeta(
    name='ops_mcq', pretty_name='Ops-MCQ',
    dataset_id='ops_mcq', subset_list=['default'],
    metric_list=['acc'], few_shot_num=0,
    train_split='dev', eval_split='val',
    tags=[...],
))
class OpsMCQAdapter(MultiChoiceAdapter):
    def record_to_sample(self, record) -> Sample:
        return Sample(input=record['question'],
                      choices=[record[k] for k in ('A','B','C','D')],
                      target=record['answer'],
                      metadata={'id': record.get('id')})
```

#### 3.2.6 其他能力一句话概览

- **评测指数 Index/Schema**：`advanced_guides/collection/` 允许自定义维度权重表 → **平台"自有总分"应基于它实现**，而不是硬编码。
- **ms-swift 全链路**：训练→部署→评测→看板一体。
- **Agent 评测**：内置 AgentLoop 与外部 Agent Bridge 两模式；Agent/代码类 benchmark 依赖 `--sandbox` 起 docker。
- **`evalscope perf`**：与 GuideLLM 重叠，本设计不使用。

---

## 4. 落地方案

### 4.1 复用现有编排，新增并列资源

现链路（已验证）：`LLMBenchmarkRunTask.run()` → `computemod.Servers.Create` 起 runner pod（`BuildRunnerPodInput`）→ `WaitServerStatus` → `execContainerSync` 跑命令 → `copyBenchmarkArtifacts` 回收 → `bench.EvaluateDataset` 判分 → `ArtifactStore.Persist` 上传 MinIO。

能力评测**复用同一 runner pod 与同一套 exec/copy/artifact 机制**，差异只有三点：镜像、命令、产物解析器。

```
                        ┌─ LLMBenchmark (perf)   → GuideLLM 镜像  → benchmarks.csv
LLMDeployment / LLM ────┤
                        └─ LLMEvalTask  (能力)    → evalscope 镜像 → reports/*.json
                                                                    reviews/*.jsonl
                                                                    predictions/*.jsonl
```

复用点：`BuildRunnerPodInput`、`execContainerSync`、`copyArtifacts`、`ArtifactStore`、`OpenBenchmarkAPIKey`、`stoppedBenchmark` 轮询、`logclient` 审计。

**不复用**：`GuideLLMSpec`、`LLMBenchmarkMetrics`、`DatasetPreflight`（性能语义），以及 `LLMBenchmark.DatasetEvaluation`（exact-match 语义）。

### 4.2 数据模型

新增 `pkg/llm/models/llm_eval_task.go`（**新表，不扩 LLMBenchmark**）：

```go
type SLLMEvalTask struct {
    db.SVirtualResourceBase
    // 目标
    LLMId, LLMDeploymentId, TargetUrl, Model, ApiKey, RequestFormat string
    Backend string  // evalscope | opencompass
    // 配置快照（可比性凭据，全部入库，UI 展示）
    EvalConfig string  // 完整 TaskConfig JSON
    Datasets     string  // JSON array
    GenerationConfig string  // temperature/top_p/n/max_tokens
    FewShotNum   int
    EvalVersion  string
    Seed         int
    Repeats      int
    EvalBatchSize int
    Limit        int
    JudgeModel   string  // 走 aiproxy 的裁判 model id
    // 编排
    State, TaskId, RunnerServerId, WorkDir, EvalImageId, NetworkId string
    StopRequested bool
    // 结果
    ReportJson, ReviewsPath, PredictionsPath, LogPath string
    TotalSamples, ScoredSamples, ExtractionFailed, JudgeFailed int
    OverallScore float64
    MetricsJson  string  // 归一化后的 metric 树
    RawReport    string
}
```

新增 `pkg/llm/models/llm_eval_suite.go`：题库集合（名称、backend、dataset ids、`dataset_args` JSON、镜像、默认 generation-config、默认 few-shot）——让"跑一次 MMLU-Pro + GSM8K + HumanEval"成为一个可选套餐而非每次手填。

新增 `pkg/llm/models/llm_leaderboard_snapshot.go`：对标快照（来源、抓取时间、模型名、能力维度、数据集、分数、归一化口径），承接 §3.1.2。

状态机对齐现有常量风格：`pending/queued/running/completed/stopped/error`，另加 `evaluating`（predictions 已回收、正在解析判分）。

### 4.3 新增代码清单

| 文件 | 内容 |
|---|---|
| `pkg/apis/llm/llm_eval_task.go` | 常量、`LLMEvalTaskCreateInput`、`LLMEvalTaskDetails`、`LLMEvalMetric` 树类型（记得 `gotypes.RegisterSerializable`） |
| `pkg/llm/benchmark/evalscope.go` | `BuildEvalScopeCommand(input) []string`、`GuideLLMEnvs` 同款的 env 注入（API key 走 env，不进 argv）、`EvalScopeRunCommand()`、`WaitSeconds()` |
| `pkg/llm/benchmark/evalscope_report.go` | 解析 `reports/<model>/<dataset>.json` → `[]LLMEvalMetric`；解析 `reviews/*.jsonl` → 统计 `status`/`extracted_prediction` 空率 |
| `pkg/llm/benchmark/opencompass.go` | 生成 `models/*.py` 配置 + `opencompass --models ... -d ...` 命令；解析 `summary/summary.csv` |
| `pkg/llm/models/llm_eval_task.go` | 模型 + Manager + `Validate` + `RunnerPodInput` |
| `pkg/llm/tasks/llm/llm_eval_run_task.go` | 编排：起 pod → 跑命令 → 回收 → 解析 → 入库 → 清理 |
| `pkg/llm/service/eval_handler.go` | 报告/明细 HTTP 接口（见 4.4） |
| `pkg/mcclient/options/llm/llm_eval_task.go` | climc 参数 |

`RunnerPodInput` 直接复用 `bench.BuildRunnerPodInput`，只把 image 换成 evalscope 镜像、Command 换成 `tail -F /workdir/evalscope.log`（与现有 guidellm 三日志同款做法），命令经 `execContainerSync` 注入。

### 4.4 HTTP / climc

已实现（P1）：

```
POST   /llm_eval_tasks                        创建并起评测
GET    /llm_eval_tasks                        列表
GET    /llm_eval_tasks/<id>                   详情（含 report / eval_spec / target_snapshot）
PATCH  /llm_eval_tasks/<id>                   改名、说明、keep_runner、密钥
DELETE /llm_eval_tasks/<id>                   删除（连带产物与 runner）
POST   /llm_eval_tasks/<id>/retry             重跑（--reuse-runner / --regrade-only）
POST   /llm_eval_tasks/<id>/stop              停止
GET    /llm_eval_tasks/<id>/artifacts         产物清单（读实际存储，不写死文件名）
GET    /llm_eval_tasks/<id>/artifacts/<type>  log|spec|target-snapshot|file?path=<run 相对路径>
```

```bash
climc llm-eval-task-create my-eval --target-url https://gw/v1 --model qwen2.5-7b-instruct \
  --eval-image <llm_image_id> --datasets general_mcq \
  --local-dataset-path /opt/evalscope/datasets/general_mcq.jsonl \
  --generation-config '{"temperature":0,"max_tokens":32}' --seed 42 --eval-batch-size 4 \
  --network-id <宿主同 wire 的网络> --runner-cpu 1 --runner-memory-mb 2048
climc llm-eval-task-list
climc llm-eval-task-show <id>
climc llm-eval-task-artifacts <id>
climc llm-eval-task-artifact <id> --path log                 # 亦 spec / target-snapshot
climc llm-eval-task-artifact <id> --path reports/stub/general_mcq.json -o report.json
climc llm-eval-task-retry <id> --reuse-runner --regrade-only   # 只重新判分，复用缓存的作答
climc llm-eval-task-stop <id>
```

从实测里长出来的接口约束，不是设计时的想当然：

- **产物清单读实际存储**，而不是硬编码 `report|reviews|predictions`：EvalScope 每个 subset 一个 `reviews/<model>/<dataset>_<subset>.jsonl`，有几个 subset 由数据集决定。清单只列 `evalscope.log/spec.json/target_snapshot.json` 三个"熟知名字"的实现，会把逐题证据藏起来——同一个接口按路径又能把它们发出去，UI 于是永远链接不到已经躺在磁盘上的东西。
- **`--regrade-only` 必须配 `--reuse-runner`**：被重新判分的作答就存在那个容器里。允许"不复用容器的复评"只会得到一次伪装成复评的全量重推理，钱是目标端点付的，报告上还看不出来。同理，`reuse_runner` 但行里已经没有 runner id（被 stop 释放、或从未创建）时直接 400，比让任务跑到 `error` 再翻日志好。
- **`regrade_only` 会改写 `eval_spec`**（写入 `use_cache` / `rerun_review`），所以"这次是复评"这件事本身是入库的、可区分的，而不是只存在于操作者的记忆里。
- **全量跑之前默认做一次 preflight**（每 subset 1 条，独立 work-dir）：拦住坏 API key、读不到的题库、以及 `extraction_failure_rate=1.0` 的模板错配，避免烧完整套请求才发现。`limit=1`、`--regrade-only`、`--skip-preflight` 会跳过。
- **`--local-dataset-path` 只允许单数据集**：它会给每个 dataset 写同一个 `local_path`；多题库离线跑必须用 `--dataset-args '{"mmlu":{"local_path":"..."},"gsm8k":{"local_path":"..."}}'`。
- **外部 `target_url` 必须带 `--network-id`**：runner 没有托管 LLM 可借网卡，缺了会拖到起 Pod 才失败。
- **未实现能力不进公开 API**：`eval_suite` / `sandbox` / `extra_args` 已从 CreateInput 拿掉；`opencompass` 后端创建时 400；`evaluating` 状态常量保留给升级兼容，但 climc 与 run task 不写入。

尚未实现（后置阶段）：`/llm_eval_tasks/<id>/samples`（逐题明细，P2 起做，先靠 `reviews/*.jsonl` 下载）、`/llm_eval_suites`、`/llm_leaderboard_snapshots`、从 MinIO 回灌后的无 keep_runner regrade、裁判走 aiproxy。

### 4.5 镜像与离线化（私有云必答题）

onecloud 是私有云，**默认无外网**，而 EvalScope 题库走 ModelScope 下载。这是集成的真正拦路虎，必须显式设计：

1. **评测镜像**：EvalScope **没有官方镜像**（Docker Hub `modelscope/evalscope` 返回 `object not found`），只能自建：`build/docker/Dockerfile.evalscope` 内 `pip install "evalscope==<ver>" sympy`（`requires-python>=3.11`，故基础镜像用 `python:3.12-slim`），**锁死版本**。用 `docker buildx` 打 **多架构 manifest**（`linux/amd64,linux/arm64`），tag 约定 `<repo>:<ver>`（无 arch 后缀）。`LLMEvalDefaultImage` 默认 `registry.cn-beijing.aliyuncs.com/cloudpods/evalscope:1.15.1`。llm 服务启动与创建评测任务时会 **自动 ensure** 对应的 `llm_image`（`llm_type=eval`，与 GuideLLM 压测镜像同套路），不必再手工 `climc llm-image-create`；若库里已有旧的 `*-amd64` / `*-arm64` 单架构标签，解析时会优先回退匹配。镜像本体仍须事先 push 到可达 registry（或节点本地 import）。

   ```bash
   make -C build/docker evalscope PIP_INDEX_URL=https://mirrors.aliyun.com/pypi/simple/
   # 可选：手工注册（一般不需要；服务会 auto-create llm_image 行）
   # climc llm-image-create --name evalscope-1.15.1 --type eval \
   #   --image registry.cn-beijing.aliyuncs.com/cloudpods/evalscope --tag 1.15.1
   ```

2. **题库离线包**：新增 `llm_eval_package`（对标现有 `SLLMBenchmarkPackage`），把数据集预先下到镜像或挂载卷（ModelScope cache 目录），并在任务里设 `MODELSCOPE_CACHE` / `--dataset-hub` 指向本地。
3. **tokenizer**：数学/代码类判分需要额外 Python 依赖（sympy、math_verify、langdetect、nltk 等）→ 全部预打进评测镜像，禁止任务运行时 pip。
4. **沙箱**：代码题（HumanEval/MBPP/LiveCodeBench）需 `--sandbox '{"enabled":true,"engine":"docker"}'`。runner pod 内跑 docker 需要 DinD 或 sidecar——**建议一期先只支持规则判分数据集，代码题二期做**。
5. **产物存放要单独回答**：`llm` 服务默认只挂了 `certs`/`config` 两个 volume，`--llm-eval-work-dir`（默认 `/opt/cloud/workspace/llm/evaluations`）落在容器可写层上——**一次升级就把历史评测的逐题证据全删了**。两条出路，二选一，且必须在部署清单里写明：
   - 配 MinIO/S3：`artifact_s3_endpoint` / `artifact_s3_access_key` / `artifact_s3_secret_key` / `artifact_s3_bucket`，评测产物落在 `artifact_s3_eval_prefix`（默认 `llm-evaluations`）下，与性能评测的 `llm-benchmarks` 前缀隔离，删除互不越界。上传成功后本地副本会被删掉，不双份占盘。
   - 或者给 `llm` Deployment 在该路径挂上持久卷。
   
   上传失败**不丢弃已产出的报告**：行上记 `artifact_storage=local` + `artifact_storage_message`（含 S3 报错原文），产物清单退化成"磁盘上有什么就列什么"。实测踩过一次：MinIO 的 root secret 与服务默认值不一致 → 全部退化成 local，pod 一重建证据就没了，而分数还在——这是最容易被当成"评测不可信"的失效模式，所以存储降级必须显式可见（`llm-eval-task-artifacts` 会一并返回 `storage` 与 `storage_message`）。


#### 4.5.1 私有云实测落地清单（arm64 k3s 环境验证）

四条在文档里看不出、但第一次真跑必踩的坑，都在 192.168.123.99 这套环境上复现过：

1. **runner 的网络必须落在计算节点所在的 wire 上。** region 的 `host_network(-1)` 过滤器会把"网络不属于该宿主任何一块网卡"的候选节点全部剔除，报错只有 `No resource are avaliable`，看不出原因。所以 `--network-id` 必须选宿主直连网段（本次为 `bcast0` 上的 `vm-network`）；OVN  overlay 网络在 pod 宿主上调度不出来。可用网络用 `climc network-list --host <host-id>` 查，`--usable` 过滤会把它们全滤掉（这些网络没有 `server_type=container`）。
2. **runner 尺寸是调度问题，不是评测问题。** 默认 `LLMEvalRunnerCPU=2 / LLMEvalRunnerMemoryMB=4096`，而 3.9GB 内存的 pod 宿主（扣掉 `mem_reserved` 与已用）只吃得下 `--runner-cpu 1 --runner-memory-mb 2048`。这两个参数只进调度请求，**故意不进 `EvalSpec`**——否则换个宿主内存就会污染分数可比性。跑之前先看 `climc host-show`，跑之后用容器 cgroup 的 `memory.max` / `memory.oom.control`（`oom_kill`）确认没有 OOM 悄悄吃掉样本。
3. **默认镜像用多架构 tag。** EvalScope 1.15.1 要求 `python>=3.11` 且**官方没有镜像**，用 `make -C build/docker evalscope`（内部 buildx amd64+arm64）推 `…/evalscope:1.15.1`。库里一个 eval 镜像都没有时创建阶段 404；旧环境若仍是 `1.15.1-arm64` 单标签，`resolveEvalImage` 会回退匹配。
4. **`exec-sync` 有 ~15s 硬超时，评测必须脱离 exec 会话运行。** region 在 15 秒左右关闭 `POST /containers/<cid>/exec-sync`，任何同步等待都会把"还在跑"误读成"跑挂了"。所以 launcher 用 `setsid` 脱离会话，再由轮询读三个标记文件：`<marker>`（完成）、`<marker>.exit`（退出码）、`<marker>.pid`（存活判定）。三个坑都实测过：漏写 `<marker>` 会让任务永远 `running`；probe 脚本用空格拼接会让 `sh` 报 `Syntax error: "then" unexpected`（必须换行拼接）；父进程退出后 EvalScope 变僵尸，只看 pid 存在会永远判成 `running`，因此存活判定要读 `/proc/<pid>/stat` 的 state 字段。
5. **runner 的释放只能走评测任务自己。** runner 容器按"防误删"创建，`climc server-delete <runner>` 会被 region 挡回来（`Virtual server is locked, cannot delete`）——服务自己能删（删除前先 `disable_delete=false`），运维手动删不行。于是 `--keep-runner` 变成单向门：容器留在宿主上占着 CPU/内存，而唯一的释放手段是连报告一起删掉任务。所以 `keep_runner` 必须可改，且改成 `false` 就是"把它放走"：`climc llm-eval-task-update <id> --keep-runner=false` 会立刻释放还活着的 runner（仅终态任务生效；运行中的容器归那次运行自己管）。宿主资源紧张时这很实际：4C/3.9GB 的 pod 宿主只塞得下一个 1C/2048MB 的 runner，忘放走的 runner 会让下一个评测直接 `sched_fail`。

### 4.6 裁判模型供给

复用 `pkg/aiproxy`：裁判模型走 aiproxy 路由与配额，任务只存 `judge_model`（catalog id），密钥由 `OpenBenchmarkAPIKey` 同源机制下发。这样主观题评测天然获得限流、审计与计量。

### 4.7 安全

- `evalscope service` 无鉴权 → **只 bind 127.0.0.1，同 Pod 内回环**；跨进程访问一律经 Go 侧 HTTP 接口 + `auth.Authenticate`。
- 评测镜像需要访问模型端点：runner pod 只挂业务网络，禁公网出口（除白名单 ModelScope）。
- API key 不进 argv（`ps` 可见）；沿用现有 `guideLLMSecretJSONPrelude` / env 注入思路。
- 代码题沙箱必须有资源上限与无网络隔离。

---

## 5. 分阶段落地

| 阶段 | 交付 | 说明 |
|---|---|---|
| **P0** | `evalscope.go` + `evalscope_report.go` + `evalscope_report_test.go`（**可单测，不需起 pod**） | 用本仓库 `.local/tmp/es-smoke/outputs*` 的真实产物做测试夹具，覆盖 score/metrics 解析与抽取失败统计 |
| **P1** | `SLLMEvalTask` + `LLMEvalRunTask` + climc，单数据集 `general_qa`/`general_mcq` 本地文件 | 打通"起 pod → 跑 → 收产物 → 入库"，题库走本地挂载，不依赖外网 |
| **P2** | 标准题库离线包 + `--limit` 快速档 + `LLMEvalSuite` 套餐 | MMLU-Pro / C-Eval / GSM8K / IFEval / LongBench-v2（纯规则判分） |
| **P3** | `LLMLeaderboardSnapshot` + 定时抓取 CDN + 对标视图（雷达图 + 来源徽标 + 快照时间） | 官方口径不自造总分 |
| **P4** | LLM-as-judge（aiproxy 供给）+ Arena pairwise + `--use-cache` 增量复评 | 主观题 |
| **P5** | 代码题沙箱（二期 DinD/sidecar 方案）+ OpenCompass 后端 + Agent 评测 | 最重，最后做 |

P0/P1 是纯 Go + Python 镜像工作，无 GPU 依赖，可并行推进。

---

## 6. 风险与对策

| 风险 | 影响 | 对策 |
|---|---|---|
| **抽取失败被当能力差** | 分数被系统性低估（实测 50%→0%） | `extraction_failure_rate` 入指标 + UI 红色阈值 + `samples --state extraction_failed` |
| 判分失败样本计入分母 | 同上 | `status!='success'` 移出分母，单独展示 |
| 配置漂移导致分数不可比 | 结论作废 | `{few_shot_num, prompt_template, eval_version, seed, generation_config}` 全量快照入库并展示 |
| 评测框架版本变更 | 分数突变 | 镜像 tag 锁版本；`eval_version` 入报告；升版本需跑基线回归 |
| OpenCompass v0→v1 配置路径重构 | 配置失效 | 只支持 v1.x；`datasets/` 扁平路径不兼容 |
| 私有云无外网下不到题库 | 任务全失败 | 离线题库包（§4.5）；任务前置校验本地 cache 存在才置 `running` |
| 依赖 CompassRank 未公开 API | 上游变更即挂 | 只同步 CDN 静态快照，且带快照时间与来源标注 |
| 大评测耗时过长 | 用户流失 | 每数据集快速档（`--limit`）+ 套件分级 quick/standard/full |
| 裁判模型不稳定 | 主观分抖动 | 锁裁判 + 正反配对调 + 展示裁判版本 |
| runner pod 内跑 docker | 越权/逃逸 | 代码题延后到 P5；必须独立沙箱节点池 |
| `evalscope perf` 与 GuideLLM 口径冲突 | 双份吞吐数字 | 明确只保留 GuideLLM 作性能口径 |

---

## 附录 A · 实测记录

- `pip install evalscope[service]` → `evalscope 1.15.1`（`requires-python >=3.11`）。
- Docker Hub `modelscope/evalscope`：`{"message":"object not found"}`（无官方镜像）。
- CLI 子命令：`perf`、`eval`、`app`(DEPRECATED→service)、`service`、`benchmark-info`、`analyze`。
- `--judge-strategy`、`--judge-model-args`、`--timeout`、`--stream`、`--sandbox-type`、`--sandbox-manager-config` 均标注 **Deprecated**。
- 服务默认 `--host 0.0.0.0 --port 9000 --outputs ./outputs`；Blueprint 前缀见 §3.2.4。
- 端到端冒烟：Flask stub OpenAI 服务 + 4 题 `general_mcq`
  - 输出 `The answer is B.` → `extracted_prediction=""` → `Correct=0 / Score=0%`
  - 输出 `答案：B` → `Correct=2 / Score=50%`（4 题中 2 题答案为 B，与预期一致）
- 产物目录实测为 `configs/ logs/ predictions/ reviews/ reports/`，`reports/<model>/<dataset>.json` 的 `schema_version=2`。

端到端（真起 runner，非本地冒烟）实测记录 · 192.168.123.99（k3s / aarch64，宿主 `armbian` 4C·3.9GB）：

| 项 | 实测值 |
|---|---|
| 任务 | `general_mcq` 4 题，`--generation-config '{"temperature":0,"max_tokens":32}'`、`--seed 42`、`--eval-batch-size 4`、`--ignore-errors` |
| runner | `evalscope:1.15.1-arm64`，1C/2048MB，宿主 `armbian`，cgroup `memory.max=2147483648`、`oom_kill=0` |
| 结果 | `average_score=0.5`、`sample_total=4`、`scored_total=4`、`status_failed=0`、`extraction_failure_rate=0.5`（与本地桩服务基线逐项一致） |
| 性能侧 | `avg_latency_seconds=0.309995`、`avg_output_tokens_per_sec=25.81`、`total_input_tokens=128`、`total_output_tokens=32` |
| 全量重跑 | 约 60s（含起容器）；`--reuse-runner --regrade-only` 复评约 30s，`eval_spec` 里落 `use_cache` + `rerun_review` |
| 产物 | MinIO `llm-evaluations` 前缀下 9 个对象（`reports/report.html`、`reports/stub/general_mcq.json`、`predictions|reviews/stub/*.jsonl`、`configs/task_config.yaml`、`logs/eval_log.log`、`evalscope.log`、`spec.json`、`target_snapshot.json`）；`--path ../../../../etc/passwd` → 400 `invalid artifact path` |

两个只有跑起来才会暴露的数量关系，记在这里免得下一个人重新发现：`extraction_failure_rate=0.5` 与 `average_score=0.5` 同时出现，正是"抽取失败被当成能力差"的现场——桩服务对一半题输出 `The answer is B.`（抽不出来），对另一半输出 `答案：B`（抽得出来）；以及抽取失败率必须与分数并列展示，否则这份报告会让人以为模型只有一半水平。

## 附录 B · 参考

- EvalScope 文档：<https://evalscope.readthedocs.io/zh-cn/latest/>
  - [简介](https://evalscope.readthedocs.io/zh-cn/latest/get_started/introduction.html)、[参数说明](https://evalscope.readthedocs.io/zh-cn/latest/get_started/parameters.html)、[服务部署](https://evalscope.readthedocs.io/zh-cn/latest/user_guides/service.html)、[自定义数据集](https://evalscope.readthedocs.io/zh-cn/latest/advanced_guides/custom_dataset/llm.html)、[OpenCompass 后端](https://evalscope.readthedocs.io/zh-cn/latest/user_guides/backend/opencompass_backend.html)、[评测指数](https://evalscope.readthedocs.io/zh-cn/latest/advanced_guides/collection/index.html)
- OpenCompass 文档：<https://doc.opencompass.org.cn/zh_CN/>；代码：[open-compass/opencompass](https://github.com/open-compass/opencompass)
  - [聚合口径](https://github.com/open-compass/opencompass/blob/main/opencompass/utils/run.py)、[评测入口](https://github.com/open-compass/opencompass/blob/main/opencompass/cli/main.py)、[主观题裁判默认值](https://github.com/open-compass/opencompass/blob/main/opencompass/tasks/subjective_eval.py)
- CompassRank 榜单：<https://rank.opencompass.org.cn/leaderboard/llm>；提交入口：<https://hub.opencompass.org.cn/home>

> 官方**未公开**能力维度聚合权重（仅公开 `raw_acc/100*10` 归一化与代码 `pass@1`），平台不得自造"官方总分"。
