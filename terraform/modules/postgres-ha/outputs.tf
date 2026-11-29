output "cluster_endpoint_ref" {
  value = "postgres-ha://${terraform_data.postgres_ha.output.instance_name}.internal:5432"
}
