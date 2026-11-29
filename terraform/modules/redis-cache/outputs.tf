output "cache_endpoint_ref" {
  value = "rediss://${terraform_data.redis_cache.output.cluster_name}.internal:6379"
}
