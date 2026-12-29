data "discord_application" "this" {}

data "discord_application_command_permissions" "guild" {
  application_id = data.discord_application.this.id
  guild_id       = "234567890123456789"

  # Restrict the lookup to one command if needed. Unknown permissions
  # (404 with Discord code 10066) yield an empty commands list for a
  # single lookup. Other errors, including unknown commands, are reported.
  # command_id = "345678901234567890"
}

output "overrides_by_command" {
  value = { for command in data.discord_application_command_permissions.guild.commands : command.id => command.permissions }
}
