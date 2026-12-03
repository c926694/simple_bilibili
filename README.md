# Simple Bilibili

视频社区项目，支持分片投稿、预约发布、多清晰度点播、弹幕、关注动态、互关私信、个性化推荐和热榜。前端使用 React、TypeScript 和 Vite，后端使用 Go 和 Gin。Docker Compose 运行 MySQL、Redis、RocketMQ、MinIO 及前后端服务。

## 本地启动

安装并启动 Docker Desktop，或使用带 Compose 插件的 Docker Engine。以下命令在仓库根目录执行。

```bash
docker compose -f docker/docker-compose.yml up -d --build --wait
```

首次启动会创建 RocketMQ 业务 Topic、自动初始化 MySQL 表结构，并初始化 MinIO 存储桶。

| 服务 | 默认地址 |
| --- | --- |
| 项目首页 | [127.0.0.1:8088](http://127.0.0.1:8088/) |
| API 健康检查 | [127.0.0.1:8080/healthz](http://127.0.0.1:8080/healthz) |
| Worker 健康检查 | [127.0.0.1:8081/healthz](http://127.0.0.1:8081/healthz) |
| MinIO 控制台 | [127.0.0.1:9001](http://127.0.0.1:9001/) |
| Prometheus | [127.0.0.1:9090](http://127.0.0.1:9090/) |
| Grafana | [127.0.0.1:3000](http://127.0.0.1:3000/) |

## 启用 Canal

首次启用 Canal 或修改订阅密码时，在现有 MySQL 容器内配置账号。自定义密码时先导出 `CANAL_MYSQL_PASSWORD`。

```bash
docker compose -f docker/docker-compose.yml up -d --wait mysql
docker compose -f docker/docker-compose.yml exec -T \
  -e CANAL_MYSQL_PASSWORD="${CANAL_MYSQL_PASSWORD:-local_canal_password}" \
  mysql sh -s < docker/canal/init-user.sh
docker compose -f docker/docker-compose.yml --profile cdc up -d --build --wait
```

后续启用 Canal 时，运行最后一条启动命令即可。Canal 订阅视频与分 P 的 MySQL Binlog，Worker 按事件删除对应视频的 Redis 缓存。

## 查看与停止

以下命令用于查看容器状态、查看日志和停止服务。

```bash
docker compose -f docker/docker-compose.yml --profile cdc ps -a
docker compose -f docker/docker-compose.yml logs -f backend worker
docker compose -f docker/docker-compose.yml --profile cdc down
```

`down` 保留 MySQL、Redis 与 MinIO 的数据卷。

## 项目文档

- [Docker 部署与配置](docs/docker-deploy.md)
- [后端架构](docs/backend-architecture.md)
- [推荐和热榜](docs/modules/recommend.md)
