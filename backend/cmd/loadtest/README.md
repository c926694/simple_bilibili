# 本地 HTTP 压测

从 `backend` 目录执行。Docker Compose 新建 MySQL 8.4、Redis 7.4、RocketMQ 5.3.4 和 MinIO 容器，服务端口绑定本机回环接口。程序使用空的 `simple_bilibili_load_test` 数据库与 Redis DB 11，启动同一份应用 API 与消费者，完成后删除 MinIO 测试桶。

```sh
mkdir -p ../.work/go-tmp
export GOTMPDIR="$PWD/../.work/go-tmp" TMPDIR="$PWD/../.work/go-tmp"
docker compose -f cmd/loadtest/compose.yaml up -d --wait
docker compose -f cmd/loadtest/compose.yaml exec -T broker sh /home/rocketmq/loadtest-init-topics.sh
go run ./cmd/loadtest -output "../.work/loadtest-$(date +%Y%m%d-%H%M%S).jsonl"
docker compose -f cmd/loadtest/compose.yaml down -v
```

压测失败时也执行最后一条命令，清理该 Compose 项目的数据库和数据卷。每轮使用独立且为空的数据库和 Redis DB，以及尚未创建的 MinIO 桶。传入其他配置时使用 `-config`，并为该轮单独部署集群名为 `LoadtestCluster` 的 RocketMQ。每个主题使用一个队列，程序用后发动态的收件箱记录确认大账号已跳过写扩散。

## 数据与请求

- 批量准备 6,013 个测试账号、36,011 条预置关注关系、一个已发布视频、100 条根评论及 300 条回复。200 个热点关注通过 HTTP 产生。压测请求使用应用 JWT，密码登录场景实际调用 bcrypt 并核对 Redis 刷新会话。
- 10 个普通作者各有 3,001 个粉丝，各发布 3 条带图动态。发布前通过 API 取得上传地址并向 MinIO 上传 PNG，发布阶段测量图片转正、数据库写入和事件投递入口。写扩散完成后核对每条动态的收件箱行数与 MinIO 配图。
- 信息流的 50 个读者均关注普通作者和拥有 6,000 个粉丝的大账号。通知的 50 个工作协程各完成两轮真实游标分页。点赞操作按账号顺序执行，观看进度覆盖 1,000 个不同账号，播放与登录使用不同的测试客户端地址。
- 视频详情预热缓存，累计完成 1,000 次读取后并发编辑标题。评论回复使用 30 个账号，每个账号发送 3 条，分别回复根评论和同一楼层内的子评论。

## 指标与断言

每个 HTTP 场景输出一条 `http` JSON 记录。耗时以秒记录，`avg`、`P50`、`P95`、`P99` 和 `Max` 以毫秒记录，包含 Go 客户端发送请求、读取响应和校验响应的时间。分位数取排序后向上取整的位置，QPS 为请求数除以场景总耗时。

`async` 记录从第一批请求启动到数据库或 Redis 达到目标的时间，以及最后一个 HTTP 请求结束后的等待时间。写扩散吞吐使用实际粉丝收件箱行数计算，作者自己的记录另外列出。异步查询每 50 毫秒检查一次。任何请求或一致性断言失败均返回非零退出码。
