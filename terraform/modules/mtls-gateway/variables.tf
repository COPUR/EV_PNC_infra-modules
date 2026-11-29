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

variable "gateway_name" {
  type = string
}
variable "truststore_secret_ref" {
  type = string
}
variable "allowed_ingress_cidrs" {
  type        = list(string)
  description = "Explicit partner/edge CIDRs; never open management ports to 0.0.0.0/0."
  validation {
    condition     = !contains(var.allowed_ingress_cidrs, "0.0.0.0/0")
    error_message = "allowed_ingress_cidrs must not contain unrestricted 0.0.0.0/0."
  }
}
variable "rate_limit_rps" {
  type    = number
  default = 2000
}
