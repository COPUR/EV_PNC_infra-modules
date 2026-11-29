output "worm_bucket_arn_ref" {
  value = "urn:storage:worm:${terraform_data.worm_bucket.output.bucket_name}"
}
