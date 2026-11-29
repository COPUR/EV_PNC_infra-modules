variable "tags" {
  description = "Mandatory cost-governance tags across EV_PNC and EV_PnC_Consent workloads."
  type        = map(string)
  validation {
    condition = alltrue([
      for k in ["project", "component", "env", "owner"] :
      contains(keys(var.tags), k) && length(trimspace(var.tags[k])) > 0
    ])
    error_message = "tags must include non-empty project, component, env, and owner keys."
  }
}

variable "cluster_name" {
  type = string
}
variable "topics" {
  description = "Map of canonical Kafka topic definitions."
  type = map(object({
    partitions     = number
    cleanup_policy = string
    retention_ms   = number
    writer_service = string
    reader_groups  = list(string)
  }))
}
