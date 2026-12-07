# 性能与容量验收

系统目标为每日至少 1,000 万 PV，对应平均约 115.74 PV/s。按每次浏览发送一次离开事件，采集链路至少按每日 2,000 万个事件设计。目标硬件上的正式容量验收尚未执行。

## 可复现基准

历史采集基准运行于 WSL2、AMD Ryzen 9 PRO 8945HS、16 个逻辑 CPU、约 14.5 GiB 内存。环境为 MariaDB 10.11.19、Redis 7.4.12 AOF、`appendfsync everysec`、Go 1.26.11、4 个消费者、16 个 HTTP 客户端、40 个页面和 200 个合成 IP。

```bash
GOSTAT_TEST_PIPELINE_PV_PER_SEC=116 \
GOSTAT_TEST_DB_DSN='独立测试库 DSN' \
GOSTAT_TEST_REDIS_ADDR='127.0.0.1:6379' \
GOSTAT_TEST_REDIS_DB=13 \
go test -mod=readonly -tags=integration ./cmd/gostat \
  -run '^$' -bench '^BenchmarkCollectionPipeline$' -benchtime=2320x -count=1 -timeout=5m
```

每轮发送 2,320 对浏览/离开事件，停发后等待队列排空，并核对 PV、离开、访问次数、UV、IP、HTTP 错误和死信。短于采样间隔的积压峰值可能遗漏。

## 已有证据

以下结果证明采集、幂等消费和聚合链路可运行，但不代表目标生产硬件容量。

| 场景 | 落库量 | HTTP P95/P99 | 积压采样峰值 | 停发后排空 |
| --- | ---: | ---: | ---: | ---: |
| 116 PV/s，20 秒 | 每类 2,320 | 2/3 ms | 4 个事件 | 1.11 秒 |
| 1,158 PV/s，6 秒 | 每类 6,948 | 3/5 ms | 11,444 个事件 | 23.86 秒 |

两档均完成事件对账，HTTP 错误和死信为 0。历史短时突发能入库，但 4 个消费者在十倍突发期间出现明显积压。

原始运行记录：

- [2026-12-02 采集基准](benchmarks/collection-20261202.txt)
- [2026-12-03 采集与突发基准](benchmarks/collection-20261203.txt)

Redis 8.0.6 已完成功能集成测试，但当前没有 Redis 8 下的正式吞吐基准；上线前必须重新测量。

## 查询与静态资源

- 首次到访查询由扫描 50,000 条 PV、1,285 个 InnoDB 页，优化为通过首次事实主键读取 2 页。复现 SQL 见 [bench-first-visit.sql](../scripts/bench-first-visit.sql)。
- 100,001 个限流身份下，连续命中同一身份的旧实现约 1.25–1.30 ms，当前实现约 85–89 ns、0 次分配。基准见 [rate_limiter_bench_test.go](../internal/httpapi/rate_limiter_bench_test.go)。
- 嵌入资源复用不可变字节后，每次 GET 分配由 5–164 KB 降至 576 B，基准约 0.70–0.72 µs；条件请求命中返回无正文 `304`。带内容版本参数的资源使用一年 `immutable` 缓存，未带版本的资源保留 5 分钟缓存。基准见 [assets_bench_test.go](../internal/httpapi/assets_bench_test.go)。
- UA 客户端、浏览器、操作系统与蜘蛛识别约 3–17 µs/事件、1 次分配，普通浏览器 UA 不会命中正则兜底。基准见 [events_test.go](../internal/ingest/events_test.go)。

## 生产验收

| 测试 | 必须保留的证据 |
| --- | --- |
| 24 小时至少 1,000 万 PV 和对应离开 | 实收、落库、重复、死信、HTTP/落库 P95/P99、每分钟积压和最大滞后 |
| 15 分钟约 1,158 PV/s 突发 | CPU、RSS、Redis 内存、AOF/磁盘 IOPS、MariaDB 锁等待和峰后排空时间 |
| Redis 重连、消费者重启、MariaDB 变慢、回填和保留任务并发 | 恢复时间、缺失/重复事件、归档覆盖、查询时延和队列余量 |
| 真实基数下 7/30/366 天趋势、去重、排行和明细 | 分接口并发 P95/P99、慢 SQL、索引页、临时表和磁盘峰值 |
| 目标数据量迁移 | 索引/归档主键重建耗时、DDL 锁等待和额外磁盘 |

测试结果应记录硬件、软件版本、并发、数据量、命令、原始输出和结论。未完成上述测试前，不得对外宣称已经达到千万级 PV 容量。
