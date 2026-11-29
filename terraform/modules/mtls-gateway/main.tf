terraform {
  required_version = ">= 1.6.0"
}

resource "terraform_data" "mtls_gateway" {
  input = {
    gateway_name          = var.gateway_name
    min_tls_version       = "TLSv1.3"
    mtls_client_auth      = "REQUIRE_AND_VERIFY"
    truststore_secret_ref = var.truststore_secret_ref
    allowed_ingress_cidrs = var.allowed_ingress_cidrs
    waf_enabled           = true
    rate_limit_rps        = var.rate_limit_rps
    tags                  = var.tags
  }
}
