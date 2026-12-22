INSERT INTO policies(group_id,revision,body,actor) VALUES('defaults',1,
'{"minutes":30,"max_targets":8,"max_queries":32,"timeout_seconds":22,"retention_days":30,"max_models":0,"model_id":"","model_version":0,"trust":"M0","thresholds":{
"aiops_cpu_percent":{"value":90},"aiops_memory_percent":{"value":90},"aiops_disk_percent":{"value":90},
"aiops_io_wait_percent":{"value":20},"aiops_http_latency_ms":{"value":1200},"aiops_http_error_percent":{"value":5},
"aiops_mysql_active_connections":{"value":150},"aiops_mysql_slow_queries":{"value":20},"aiops_redis_latency_ms":{"value":50},
"aiops_redis_hit_percent":{"value":80,"low":true}}}', 'installer');
