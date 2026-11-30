# Docker 部署说明

## 1. 组件编排清单

`docker/docker-compose.yml` 设置项目名为 `simple_bilibili`。主要服务如下。

| 服务名 | 镜像 / 构建文件 | 端口映射 | 职责说明 |
| :--- | :--- | :--- | :--- |
| `mysql` | `mysql:8.4` | `3306:3306` | 业务数据库持久化，配置健康检查与持久化卷 `mysql_data` |
| `redis` | `redis:7.4-alpine` | `6379:6379` | 缓存、限流与推荐召回池，开启 AOF 持久化卷 `redis_data` |
| `minio` | `cgr.dev/chainguard/minio:latest` | `9000:9000`、`9001:9001` | S3 兼容对象存储（图片、视频与 HLS 切片），持久化卷 `minio_data`，9001 为 Web 控制台 |
| `rmqnamesrv` | `apache/rocketmq:5.3.4` | `9876:9876` | RocketMQ NameServer，JVM 堆内存限制为 256MB |
| `rmqbroker` | `apache/rocketmq:5.3.4` | `10911:10911`、`10909:10909` | RocketMQ Broker，挂载 `docker/rocketmq/broker.conf`，关闭自动建 Topic，JVM 堆内存限制为 512MB |
| `rmq-topic-init` | `apache/rocketmq:5.3.4` | 无 | 一次性初始化服务（`restart: "no"`），在 `rmqbroker` 健康后执行 `docker/rocketmq/init-topics.sh` 自动创建全部业务 Topic，完成后正常退出 |
| `backend` | `docker/backend.Dockerfile` | `8080:8080` | 提供 HTTP 和 WebSocket，启动时执行内嵌迁移 SQL，并初始化 Redis 与 MinIO 连接 |
| `worker` | `docker/backend.Dockerfile` | `8081:8081` | 执行视频转码、RocketMQ 消费和后台定时任务，提供健康检查与监控端点 |
| `frontend` | `docker/frontend.Dockerfile` | `8088:80` | Nginx 托管前端构建产物，挂载 `docker/nginx/default.conf` 处理 SPA 路由回退及 `/api/`、`/healthz`、`/storage/`、`/ws/` 反向代理 |

## 2. Dockerfile 构建代理与缓存策略

### 2.1 Go 后端（`docker/backend.Dockerfile`）
- 采用两阶段构建（`golang:1.26-alpine` 编译 + `alpine:3.23` 运行），最终镜像不包含 Go 编译工具链与源码。
- 通过构建参数 `ARG GOPROXY=https://goproxy.cn,direct` 与 `ARG APK_MIRROR=mirrors.aliyun.com` 配置 Go 模块代理与 Alpine 镜像源。
- 先拷贝 `go.mod` 与 `go.sum` 执行 `go mod download`，再拷贝业务代码执行 `go build`，源码变更时复用模块下载缓存层。

### 2.2 前端 Nginx（`docker/frontend.Dockerfile`）
- 采用两阶段构建（`node:24-alpine` 打包 + `nginx:1.28-alpine` 静态托管）。
- 通过构建参数 `ARG NPM_REGISTRY=https://registry.npmmirror.com` 配置 npm 代理镜像源。
- 先拷贝 `package.json` 与 `package-lock.json` 执行 `npm ci`，再拷贝源码执行 `npm run build` 产出 `dist/`。

## 3. 自动初始化机制

### 3.1 Go 启动自动数据库迁移
- `backend/migrations/embed.go` 通过 `//go:embed *.up.sql` 将全部迁移脚本打包进 Go 二进制文件。
- `backend` 每次启动连上 MySQL 后自动获取会话锁 `GET_LOCK('simple_bilibili_schema_migrate', 30)`，检查 `schema_migrations` 表并按版本号顺序幂等执行新增的 `.up.sql` 脚本，无需单独维护迁移容器。

### 3.2 MinIO 自动建桶与 Nginx 同源代理
- `backend` 启动连接 MinIO 时自动检查并创建目标 Bucket（默认 `bilibili`），为 `avatars/*`、`covers/*`、`dynamics/*`、`hls/*` 前缀配置匿名只读策略；MinIO 容器通过 `MINIO_API_STALE_UPLOADS_EXPIRY=24h` 周期自动清理超时未合并的废弃分片。
- Nginx 在 `docker/nginx/default.conf` 中提供两条对象存储通路：`/storage/` 反向代理至 `http://minio:9000/bilibili/` 供前端同源访问公开资源；`/bilibili/` 关闭请求缓冲（`proxy_request_buffering off;`）并透传 `Host` 供浏览器使用预签名 URL 同源直传图片与视频分片。本地可通过 `http://127.0.0.1:9001` 访问 MinIO 控制台（默认账号 `simple_bilibili_minio`、密码 `local_minio_password`）。

### 3.3 RocketMQ Topic 自动创建
`rmqbroker` 在 `docker/rocketmq/broker.conf` 中设置 `autoCreateTopicEnable = false`，由专门的 `rmq-topic-init` 容器负责在启动链路中显式创建 Topic：
1. `rmq-topic-init` 依赖 `rmqbroker` 健康检查通过后启动。
2. `docker/rocketmq/init-topics.sh` 先轮询 `mqadmin clusterList` 确认 Broker 已注册到 `rmqnamesrv:9876`。
3. 依次通过 `mqadmin updateTopic` 创建业务 Topic，包含预约发布使用的 `video_publish_topic` 和 Canal 使用的 `video_cache_change_topic`。
4. `backend` 通过 `depends_on` 的 `condition: service_completed_successfully` 等待 `rmq-topic-init` 成功退出后再启动。

### 3.4 Canal 视频缓存失效

首次启用 Canal 或更新订阅密码时，在 MySQL 容器内执行账号配置。自定义密码时，在执行以下命令前导出 `CANAL_MYSQL_PASSWORD`，供配置脚本和 Canal 共同使用。

```bash
docker compose -f docker/docker-compose.yml up -d --wait mysql
docker compose -f docker/docker-compose.yml exec -T \
  -e CANAL_MYSQL_PASSWORD="${CANAL_MYSQL_PASSWORD:-local_canal_password}" \
  mysql sh -s < docker/canal/init-user.sh
docker compose -f docker/docker-compose.yml --profile cdc up -d --build --wait
```

脚本为 `canal` 账号授予复制权限及业务库读取权限，账号保存在 MySQL 数据卷。MySQL 以 `ROW` 格式记录完整行，Canal 将 `video` 和 `video_part` 的变更发送至 `video_cache_change_topic`。Worker 只删除受影响视频的详情和摘要键。

压测环境启用 `cdc` 时，同样在测试 MySQL 容器内配置账号。使用 `backend/cmd/loadtest/compose.yaml`，将 `CANAL_MYSQL_PASSWORD` 设为 `loadtest_canal_password`，创建 RocketMQ Topic 后再启动 `canal`。

`canal_position` 保存 Canal 的消费位置。检查订阅可执行 `docker compose -f docker/docker-compose.yml --profile cdc exec canal tail -n 40 /home/admin/canal-server/logs/example/example.log`。

### 3.5 预约发布和私信

投稿可提供未来 72 小时内的 RFC3339 时间 `scheduled_publish_at`。作者通过 `PUT /api/v1/videos/:bvid/publication` 设置预约（`schedule`）、取消预约（`cancel`）或立即发布（`publish`）。预约稿件在全部分 P 就绪后由 Worker 处理到点发布，公开页面以 `published_at` 展示实际发布时间。

互相关注的用户可以通过 `POST /api/v1/private/messages` 发送文字私信。历史和已读位置使用会话 HTTP 接口，在线更新使用 `/ws/private-messages`，由 Nginx 的 `/ws/` 路径转发。

## 4. 启动与停止命令

升级至半衰期热榜时，先执行 `docker compose -f docker/docker-compose.yml stop worker`，再构建并启动 API 和 Worker。迁移清零旧排序分，累计互动计数继续保留。新榜单从切换后的互动开始计分。

在仓库根目录执行：

```bash
# 构建并后台启动全部服务
docker compose -f docker/docker-compose.yml up -d --build

# 查看各容器健康状态与 Topic 初始化退出状态
docker compose -f docker/docker-compose.yml ps -a

# 查看 Go 后端启动迁移与服务日志
docker compose -f docker/docker-compose.yml logs backend

# 查看 Topic 自动创建日志
docker compose -f docker/docker-compose.yml logs rmq-topic-init

# 停止并清理容器
docker compose -f docker/docker-compose.yml down
```
