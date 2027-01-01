output "mirrormaker2_name" {
  value = var.name
}

output "replicated_topics" {
  value = var.topics_allowlist
}

output "cross_dc_route" {
  value = "${var.source_region}->${var.target_region}"
}
