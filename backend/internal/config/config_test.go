package config

import (
	"path/filepath"
	"testing"
	"time"
)

var examplePath = filepath.Join("..", "..", "configs", "config.example.yaml")

func TestLoadExample(t *testing.T) {
	cfg, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.App.HTTPAddr != "127.0.0.1:8080" || cfg.App.WorkerHTTPAddr != "127.0.0.1:8081" || cfg.App.ShutdownTimeout != 10*time.Second {
		t.Errorf("app 配置值: %+v", cfg.App)
	}
	if cfg.MySQL.Database != "simple_bilibili" || cfg.MySQL.ConnectTimeout != 5*time.Second {
		t.Errorf("MySQL 数据库和连接时限: %q/%v", cfg.MySQL.Database, cfg.MySQL.ConnectTimeout)
	}
	if cfg.MySQL.MaxOpenConns != 60 || cfg.MySQL.MaxIdleConns != 60 ||
		cfg.MySQL.ConnMaxLifetime != 15*time.Minute || cfg.MySQL.ConnMaxIdleTime != 5*time.Minute {
		t.Error("MySQL 连接池默认值与示例配置不符")
	}
	if cfg.Redis.Addr != "127.0.0.1:6379" || cfg.Redis.DB != 0 {
		t.Errorf("Redis 地址和数据库编号: %q/%d", cfg.Redis.Addr, cfg.Redis.DB)
	}
	if cfg.MinIO.Bucket != "bilibili" || cfg.MinIO.Secure {
		t.Errorf("MinIO 存储桶和 HTTPS 开关: %q/%t", cfg.MinIO.Bucket, cfg.MinIO.Secure)
	}
	if cfg.MinIO.PublicEndpoint != "127.0.0.1:8088" || cfg.MinIO.PublicSecure {
		t.Errorf("MinIO 浏览器地址和 HTTPS 开关: %q/%t", cfg.MinIO.PublicEndpoint, cfg.MinIO.PublicSecure)
	}
	if len(cfg.RocketMQ.NameServers) != 1 || cfg.RocketMQ.NameServers[0] != "127.0.0.1:9876" {
		t.Errorf("RocketMQ NameServer 地址: %v", cfg.RocketMQ.NameServers)
	}
	if cfg.JWT.AccessTTL != 15*time.Minute || cfg.JWT.RefreshTTL != 168*time.Hour {
		t.Errorf("JWT 令牌有效期: %v/%v", cfg.JWT.AccessTTL, cfg.JWT.RefreshTTL)
	}
	if cfg.FFmpeg.Binary != "ffmpeg" || cfg.FFmpeg.ProbeBinary != "ffprobe" {
		t.Errorf("FFmpeg 配置值: %+v", cfg.FFmpeg)
	}
	if cfg.FFmpeg.TaskTimeout != 10*time.Minute {
		t.Errorf("FFmpeg 转码资源配置值: %+v", cfg.FFmpeg)
	}
}

func TestLoadEnvironmentOverrides(t *testing.T) {
	t.Setenv("BILIBILI_APP_HTTP_ADDR", ":9001")
	t.Setenv("BILIBILI_APP_WORKER_HTTP_ADDR", ":9002")
	t.Setenv("BILIBILI_MYSQL_PASSWORD", "")
	t.Setenv("BILIBILI_MYSQL_MAX_OPEN_CONNS", "32")
	t.Setenv("BILIBILI_MYSQL_MAX_IDLE_CONNS", "24")
	t.Setenv("BILIBILI_MYSQL_CONN_MAX_LIFETIME", "7m")
	t.Setenv("BILIBILI_MYSQL_CONN_MAX_IDLE_TIME", "90s")
	t.Setenv("BILIBILI_REDIS_DB", "2")
	t.Setenv("BILIBILI_MINIO_SECURE", "true")
	t.Setenv("BILIBILI_MINIO_PUBLIC_ENDPOINT", "uploads.example.test:443")
	t.Setenv("BILIBILI_MINIO_PUBLIC_SECURE", "true")
	t.Setenv("BILIBILI_ROCKETMQ_NAME_SERVERS", "mq1:9876,mq2:9876")
	t.Setenv("BILIBILI_JWT_ACCESS_TTL", "30m")
	t.Setenv("BILIBILI_FFMPEG_BINARY", "/usr/local/bin/ffmpeg")
	t.Setenv("BILIBILI_FFMPEG_TASK_TIMEOUT", "2m")

	cfg, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.App.HTTPAddr != ":9001" || cfg.App.WorkerHTTPAddr != ":9002" || cfg.MySQL.Password != "" || cfg.Redis.DB != 2 || !cfg.MinIO.Secure {
		t.Error("app、mysql、redis 或 minio 环境变量覆盖失败")
	}
	if cfg.MySQL.MaxOpenConns != 32 || cfg.MySQL.MaxIdleConns != 24 ||
		cfg.MySQL.ConnMaxLifetime != 7*time.Minute || cfg.MySQL.ConnMaxIdleTime != 90*time.Second {
		t.Error("MySQL 连接池环境变量覆盖失败")
	}
	if cfg.MinIO.PublicEndpoint != "uploads.example.test:443" || !cfg.MinIO.PublicSecure {
		t.Error("MinIO 浏览器地址或 HTTPS 开关覆盖失败")
	}
	if len(cfg.RocketMQ.NameServers) != 2 || cfg.RocketMQ.NameServers[0] != "mq1:9876" || cfg.RocketMQ.NameServers[1] != "mq2:9876" {
		t.Errorf("RocketMQ NameServer 地址: %v", cfg.RocketMQ.NameServers)
	}
	if cfg.JWT.AccessTTL != 30*time.Minute || cfg.FFmpeg.Binary != "/usr/local/bin/ffmpeg" {
		t.Error("jwt 或 ffmpeg 环境变量覆盖失败")
	}
	if cfg.FFmpeg.TaskTimeout != 2*time.Minute {
		t.Errorf("FFmpeg 环境变量覆盖后的值: %+v", cfg.FFmpeg)
	}
	if cfg.MySQL.Database != "simple_bilibili" || cfg.JWT.RefreshTTL != 168*time.Hour {
		t.Error("未设置环境变量的配置应保留 YAML 中的值")
	}
}

func TestLoadRejectsInvalidMySQLPool(t *testing.T) {
	for _, invalid := range []struct{ key, value string }{
		{"BILIBILI_MYSQL_MAX_OPEN_CONNS", "0"},
		{"BILIBILI_MYSQL_MAX_IDLE_CONNS", "-1"},
		{"BILIBILI_MYSQL_CONN_MAX_LIFETIME", "0s"},
		{"BILIBILI_MYSQL_CONN_MAX_IDLE_TIME", "-1s"},
	} {
		t.Run(invalid.key, func(t *testing.T) {
			t.Setenv(invalid.key, invalid.value)
			if _, err := Load(examplePath); err == nil {
				t.Fatalf("应拒绝 %s=%s", invalid.key, invalid.value)
			}
		})
	}
}

func TestLoadRejectsInvalidConfiguration(t *testing.T) {
	t.Setenv("BILIBILI_APP_SHUTDOWN_TIMEOUT", "0s")

	if _, err := Load(examplePath); err == nil {
		t.Fatal("加载零时长的停机配置时应返回错误")
	}
}

func TestLoadMinIOPublicEndpointDefault(t *testing.T) {
	t.Setenv("BILIBILI_MINIO_ENDPOINT", "minio.example.test:9000")
	t.Setenv("BILIBILI_MINIO_PUBLIC_ENDPOINT", "")

	cfg, err := Load(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MinIO.PublicEndpoint != cfg.MinIO.Endpoint {
		t.Fatalf("MinIO 浏览器地址为 %q，期望 %q", cfg.MinIO.PublicEndpoint, cfg.MinIO.Endpoint)
	}
}
