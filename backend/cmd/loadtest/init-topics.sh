#!/bin/sh
set -eu

attempt=0
until sh mqadmin clusterList -n namesrv:9876 | grep -q LoadtestCluster; do
  attempt=$((attempt + 1))
  if [ "$attempt" -ge 20 ]; then
    exit 1
  fi
  sleep 1
done

for name in video_transcode video_stat_sync danmaku_persist user_behavior watch_history_sync dynamic_fanout notification video_publish video_cache_change; do
  sh mqadmin updateTopic -n namesrv:9876 -b 127.0.0.1:41865 -t "${name}_topic" -r 1 -w 1
done
