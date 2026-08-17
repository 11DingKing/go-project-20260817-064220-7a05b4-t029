# goldpricer — 金店连锁门店每日黄金报价与以旧换新计价工具

金店连锁门店营业前的批量为价工具。依据国际金价基准、黄金税收新政参数与各门店浮动系数，
批量计算不同克重档位饰品的挂牌价、工费、旧金回收折价与以旧换新抵扣额，生成本店价目表，
并输出异常清单与建议补货克重。工具内置版本化的价目表状态管理：计算失败自动回滚到上一次
冻结版本，相同输入重复执行幂等，收银员与销售顾问权限分离。

## 特性

- 读取本地 JSON 文件：当日金价参数（基准价/回收系数/阈值）、税收新政（增值税+消费税）、克重档位、门店浮动系数、库存克重与损耗率。
- 按规则计算：挂牌价/克、工费/克、售价/克、旧金回收价/克、以旧换新抵扣额、建议补货克重。
- 异常检测：金价超阈值、库存低于安全线、新旧价差倒挂。
- 版本化状态目录（`.goldpricer`）：原子提交、幂等重算、失败回滚到上一次良好版本。
- 角色权限：收银员（cashier）只读当日已冻结价格；销售顾问（consultant）可调整赠品额度但不得改动克重基准价。
- 结构化 JSON 输出与终端表格输出。
- 稳定退出码：`0` 成功，`2` 参数非法，`3` 数据越界，`4` 计算失败。

## 项目结构

```
cmd/goldpricer/      CLI 入口与子命令分发
internal/model/      领域类型、校验与分类错误
internal/input/      本地 JSON 读取、交叉校验、幂等哈希
internal/pricing/    挂牌价/工费/售价引擎与以旧换新/回收计价
internal/audit/      异常检测（金价/库存/价差倒挂）
internal/state/      版本化状态存储、原子提交、幂等、回滚
internal/output/     价目表/补货/异常组装、原子写盘、终端表格
internal/permissions 角色授权与赠品额度校验
internal/compute/    编排：并发计价、上下文取消、提交与失败恢复
examples/            示例输入文件
```

## 构建

需要 Go 1.26。

```bash
go build -o goldpricer ./cmd/goldpricer
# 或
make build
```

## 主要命令

```text
goldpricer compute --prices <p.json> --stores <s.json> --inventory <i.json> \
                   --state-dir <dir> [--out <dir>]
goldpricer show    --state-dir <dir> [--version <ver>] [--store <id>] \
                   [--role cashier|consultant] [--format table|json]
goldpricer adjust  --state-dir <dir> --store <id> --amount <n> --role consultant
goldpricer rollback --state-dir <dir> [--role consultant]
goldpricer version --state-dir <dir>
```

- `compute`：批量计算并冻结当日价目表，写入状态目录；`--out` 额外输出展示用 JSON。
- `show`：读取已冻结价目表（收银员/销售顾问可读），支持表格或 JSON、按门店过滤。
- `adjust`：销售顾问调整某门店赠品额度（仅在 `[0, max_gift_allowance]` 内），不改动基准价。
- `rollback`：回滚到上一次良好价目表版本。
- `version`：查看当前版本信息。

## 输入文件格式

三类本地 JSON 文件：

`prices.json`（当日金价参数与税收新政、克重档位）：

```json
{
  "price": { "benchmark": 500.0, "recycle_coeff": 0.98, "min_threshold": 300.0, "max_threshold": 800.0 },
  "tax":   { "name": "2026黄金税收新政", "vat_rate": 0.13, "consumption_rate": 0.05 },
  "tiers": [
    { "id": "t1", "name": "5g以下", "min_grams": 0, "max_grams": 5,
      "markup_per_gram": 12.0, "work_fee_per_gram": 8.0, "loss_rate": 0.02 }
  ]
}
```

`stores.json`（门店浮动系数、回收系数覆盖、安全线、赠品额度）：

```json
[
  { "id": "BJ01", "name": "北京旗舰店", "floating_coeff": 1.02, "recycle_coeff": 0,
    "safety_line_grams": 200.0, "gift_allowance": 50.0, "max_gift_allowance": 200.0 }
]
```

`inventory.json`（各门店各档位库存克重）：

```json
[ { "store_id": "BJ01", "tier_id": "t1", "grams": 80.0 } ]
```

字段含义见 `internal/model`。未知字段会被拒绝；负值或越界会返回退出码 `3`。

## 计价规则

- 税/克 = `benchmark * (vat_rate + consumption_rate)`
- 挂牌价/克 = `(benchmark + 税/克) * floating_coeff + tier.markup_per_gram`
- 售价/克 = `挂牌价/克 + tier.work_fee_per_gram`
- 回收价/克 = `benchmark * 门店回收系数`（门店为 `0` 时取全局 `recycle_coeff`）
- 以旧换新抵扣额 = `回收价/克 * 克重 * (1 - tier.loss_rate)`
- 建议补货克重 = `max(0, safety_line_grams - 门店库存总克重)`

## 输出

`compute --out <dir>` 与状态目录中每个版本都包含三个 JSON：

- `price_list.json`：版本号、基准金价、综合税率、各门店各档位价目行（含挂牌价/工费/售价/回收价/克、样品售价与以旧换新抵扣、赠品额度）。
- `anomalies.json`：异常清单（`PRICE_BELOW_THRESHOLD` / `PRICE_ABOVE_THRESHOLD` / `INVENTORY_BELOW_SAFETY` / `PRICE_INVERSION`）。
- `replenishment.json`：各门店当前库存、安全线与建议补货克重。

## 幂等与失败恢复

- 输入经规范化后计算 SHA-256 哈希；相同哈希且已有 `active` 版本时，`compute` 直接返回该版本（幂等），不产生新版本。
- 版本文件通过 临时文件+重命名 原子写入；清单（`manifest.json`）最后更新，更新失败则删除新建版本目录，当前版本保持不变（即自动回滚到上一次冻结版本）。
- 计算过程失败（含上下文取消）不会提交，状态保持上一次良好版本。
- `rollback` 显式将当前版本回退到 `last_good_version`。

## 测试

```bash
go test -timeout=120s -count=1 ./...
# 或
make test
```

覆盖：正常路径、参数/数据错误路径、状态迁移（提交/幂等/回滚）、并发计价与上下文取消、失败恢复、角色授权边界。

## Docker

构建镜像（支持 amd64 与 arm64）：

```bash
# 本机构建
docker build -t goldpricer:1.0 .

# 多架构构建（需要 buildx）
docker buildx build --platform linux/amd64,linux/arm64 -t goldpricer:1.0 .
```

运行（把示例输入挂载进容器）：

```bash
docker run --rm \
  -v "$(pwd)/examples:/data:ro" \
  -v "$(pwd)/.goldpricer:/state" \
  -v "$(pwd)/output:/out" \
  goldpricer:1.0 compute \
    --prices /data/prices.json \
    --stores /data/stores.json \
    --inventory /data/inventory.json \
    --state-dir /state --out /out

# 收银员查看已冻结价目表
docker run --rm -v "$(pwd)/.goldpricer:/state:ro" goldpricer:1.0 show --state-dir /state --role cashier
```

镜像为静态二进制 + alpine 运行时，仅保留可执行入口，无需暴露端口。
