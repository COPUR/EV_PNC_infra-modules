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

variable "name" {
  description = "Strimzi KafkaMirrorMaker2 resource name."
  type        = string
}

variable "x10_baseline_validated" {
  description = "Gate: must be true only after X-10 national-scale throughput baseline validation."
  type        = bool
  validation {
    condition     = var.x10_baseline_validated == true
    error_message = "INFM-07 requires X-10 national-scale throughput baseline validation before deploying MirrorMaker 2."
  }
}

variable "x10_national_throughput_msg_per_s" {
  description = "Measured X-10 national-scale throughput baseline in messages/sec (>= 200)."
  type        = number
  validation {
    condition     = var.x10_national_throughput_msg_per_s >= 200
    error_message = "x10_national_throughput_msg_per_s must be at least 200 msg/s."
  }
}

variable "source_cluster_alias" {
  type = string
}

variable "source_region" {
  type = string
}

variable "source_bootstrap_servers" {
  type = string
}

variable "target_cluster_alias" {
  type = string
}

variable "target_region" {
  type = string
}

variable "target_bootstrap_servers" {
  type = string
}

variable "topics_allowlist" {
  description = "Explicit non-wildcard EV PnC and Consent topics replicated across data centers."
  type        = list(string)
  validation {
    condition     = length(var.topics_allowlist) > 0 && !contains(var.topics_allowlist, ".*")
    error_message = "topics_allowlist must be non-empty and must never use wildcard '.*'."
  }
}

variable "replicas" {
  description = "KafkaMirrorMaker2 Connect worker replicas (>= 2 for HA)."
  type        = number
  default     = 2
  validation {
    condition     = var.replicas >= 2
    error_message = "replicas must be >= 2 for cross-DC Connect worker high availability."
  }
}
