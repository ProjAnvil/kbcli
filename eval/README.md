# kbcli eval layer

`uv + Python` 工程。通过 kbcli 无头命令评测 engine，输出分类型分数并按基线门禁。

不增加 kbcli 子命令。入口是 `uv run eval`。

## 快速开始

```bash
cd eval
cp .env.template .env
uv sync --python 3.13
uv run eval run --dataset datasets/smoke --kbcli /path/to/kbcli --out results/smoke.json
```

构建 kbcli：

```bash
cd .. && go build -o /tmp/kbcli-eval-bin ./cmd/kbcli
```

## 命令

```bash
uv run eval run --dataset <dir> --kbcli <bin> [--top-k N] [--answers] [--semantic]
uv run eval run --dataset <dir> --kbcli <bin> --force-reindex
uv run eval run --dataset <dir> --kbcli <bin> --profile pro
uv run eval matrix --dataset <dir> --kbcli <bin> --out-dir results
uv run eval baseline --report <report.json> --out <baseline.json>
uv run eval gate --report <report.json> --baseline <baseline.json> [--tolerance F]
```

`run` 输出 JSON 报告，含 `all` / `zh` / `en` / `mixed` 分桶。

指标：`recall@k`、`hit_rate`、`mrr`、`ndcg@k`、`latency_p50_ms`、`latency_p95_ms`。

`--semantic` 用 DeepEval 跑自定义指标。不调用 judge。语义类 judge 需要 `.env` 里的 `DEEPEVAL_*`。

## 配置来源

优先级：`env > dataset > default`。

kbcli 子进程收到 `.env.template` / `.env` 里的 `KBCLI_*` 变量。Go 配置层已支持覆盖。

切换 LLM provider 示例：

```
KBCLI_CHAT_PROVIDER=openai
KBCLI_BASE_URL=https://dashscope.aliyuncs.com/compatible-mode/v1
KBCLI_API_KEY=sk-...
KBCLI_MODEL=qwen-plus
```

`KBCLI_CONFIG_FILE` 指向隔离配置，位于临时工作目录。不写用户 `~/.kbcli/config.yaml`。

可用键见 `kbcli config keys`。env 名为 `KBCLI_` + 大写键名。`api_key` → `KBCLI_API_KEY`。

## 公开数据集

MIRACL 子集按 qrels 提到的 docid 抽取，避免下载全量 corpus。

```bash
uv run eval fetch --lang zh --out datasets/miracl-zh
uv run eval fetch --lang en --out datasets/miracl-en --limit-queries 80
```

分片缓存在 `/tmp/miracl-shards`。zh 全量 10 片约 700MB，产出 3,786 文档 / 393 查询。en 全量 66 片约 4.8GB；用 `--limit-queries` 缩小所需 docid，脚本在找齐后提前停止。

`--max-shards N` 限制扫描分片数，用于快速抽样。产出文件被 gitignore，manifest.json 保留版本化。

bank-rag-benchmark（方案 C）保留；中文 100 PDF + 450 用例。需要时再接。

## 档位测试

三档由引擎 `ApplyProfile()` 强制，`lite` / `pro` 会覆盖部分查询字段。

```
lite   hash 向量，rerank 关，translation 由引擎强制为 auto
pro    rembed + hybrid + local_maxsim，引擎强制 7 个字段
custom 不强制；使用 .env 里的手动设置
```

用单个 `.env` 放共享设置（provider、key、judge）。档位用 CLI 选：

```bash
uv run eval run --dataset datasets/smoke --kbcli /tmp/kbcli-eval-bin --profile lite
uv run eval run --dataset datasets/smoke --kbcli /tmp/kbcli-eval-bin --profile pro
uv run eval run --dataset datasets/smoke --kbcli /tmp/kbcli-eval-bin --profile custom
```

一次跑三档：

```bash
uv run eval matrix --dataset datasets/smoke --kbcli /tmp/kbcli-eval-bin --out-dir results
```

输出 `results/lite.json`、`results/pro.json`、`results/custom.json`。`pro` 需要 rembed 权重。

`lite` 和 `pro` 强制 `query_translation=auto`。无 LLM key 时中文查询会等超时。
用 `--lang en` 只跑英文子集：

```bash
uv run eval matrix --dataset datasets/smoke --kbcli /tmp/kbcli-eval-bin --lang en
```

实测英文子集三档 p95：lite 13ms、pro 434ms、custom 13ms。

不要为每个档位建独立 env 文件。档位差异由引擎定义，复制 env 会造成漂移。CLI 显式参数优先于 `.env`。

## Batch runner

评测不再每条查询启动一个 kbcli 进程。改用 `kbcli-batch`：一次 `engine.Open()`，进程常驻，循环查询。

```bash
cd .. && go build -o /tmp/kbcli-batch ./cmd/kbcli-batch
cd eval
uv run eval run --dataset datasets/miracl-zh --kbcli /tmp/kbcli-eval-bin \
  --batch-bin /tmp/kbcli-batch --profile custom
```

`--batch-bin` 默认取 `--kbcli` 同目录下的 `kbcli-batch`。

`kbcli-batch` 读 stdin 的 JSONL 查询，写 stdout 的 JSONL 结果。不是 kbcli 子命令，不改 engine spec。实现在 `internal/app/batch.go` 与 `cmd/kbcli-batch/main.go`。

实测 MIRACL zh 393 查询从 2.3 小时降到不足 1 秒。首条查询含索引加载约 247ms，后续约 3ms/条。

延迟报告分两类：

- `latency_ms` 来自引擎内部计时，不含进程启动。
- CLI subprocess cold path 约 20s/次，不作为引擎性能。

## 索引缓存

索引缓存在 `.cache/<dataset>/`，含固定路径的 `documents/`、`index.kbvec`、`fingerprint.json`。

指纹覆盖 corpus 内容、`KBCLI_EMBEDDER` / `EMBED_MODEL` / `CHUNK_SIZE` / `CHUNK_OVERLAP` / `SECTION_SIZE` / `CHUNK_STRATEGY`、kbcli 版本。命中则跳过 index。

```bash
uv run eval run --dataset datasets/smoke --kbcli /tmp/kbcli-eval-bin
# 第二次运行不重建索引
uv run eval run --dataset datasets/smoke --kbcli /tmp/kbcli-eval-bin --force-reindex
```

`--reuse-index <path>` 直接指定已有 `.kbvec`，跳过构建和指纹校验。

`.cache/` 已 gitignore。下载语料放 `datasets/<name>/documents/`，同样忽略。

## 数据集格式

```
datasets/<name>/
  corpus.jsonl
  queries.jsonl
  qrels.tsv
  manifest.json
```

`corpus.jsonl`：

```json
{"id":"d001","title":"Topic","text":"body"}
```

`queries.jsonl`：

```json
{"id":"q001","lang":"zh","type":"fact","text":"问题","reference":"参考答案"}
```

`qrels.tsv` 为 TREC 四列：

```
q001	0	d001	2
```

`lang` 可省略，自动识别。`type` 建议值：`fact`、`multi_hop`、`noise`、`reject`、`counterfactual`、`translation`。

内置 `datasets/smoke` 用于链路验证，不作为质量门禁。

## 基线

```bash
uv run eval baseline --report results/smoke.json --out baselines/smoke.json
uv run eval gate --report results/new.json --baseline baselines/smoke.json --tolerance 0.02
```

基线只记录 `recall_at_*`。`gate` 失败返回退出码 1。

## 实现边界

- 检索指标为确定性指标，不依赖 LLM judge。
- `answer` 字段只在 `--answers` 时填充。回答质量需另行判分。
- kbcli 无头命令每次启动一个进程。大语料集耗时较高。
- `search --json` 兼容裸数组和 `{query, result}` 两种形状。

## 结构

```
src/kbcli_eval/
  cli.py       命令入口
  config.py    .env 与子进程环境
  dataset.py   三件套加载
  runner.py    kbcli 子进程驱动
  metrics.py   DeepEval 自定义指标
  baseline.py  基线与门禁
```
