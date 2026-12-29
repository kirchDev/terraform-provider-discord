data "discord_application" "this" {}

data "discord_application_role_connection_metadata" "community" {
  application_id = data.discord_application.this.id
}

output "linked_role_criteria" {
  value = { for record in data.discord_application_role_connection_metadata.community.records : record.key => record.description }
}
