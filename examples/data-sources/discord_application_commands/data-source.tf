data "discord_application" "this" {}

data "discord_application_commands" "global" {
  application_id = data.discord_application.this.id
}

output "entry_point_ids" {
  value = [for command in data.discord_application_commands.global.commands : command.id if command.type == 4]
}
