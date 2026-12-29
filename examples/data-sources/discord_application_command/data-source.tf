data "discord_application" "this" {}

data "discord_application_command" "upload" {
  application_id = data.discord_application.this.id
  guild_id       = "234567890123456789"
  command_id     = "345678901234567890"
}

output "command_options" {
  value = jsondecode(data.discord_application_command.upload.options_json)
}
