output "namespace_name" {
  value = terraform_data.namespace_spec.output.name
}
output "applied_labels" {
  value = terraform_data.namespace_spec.output.labels
}
