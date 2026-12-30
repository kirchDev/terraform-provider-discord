data "discord_application_bot" "this" {}

output "bot_username" {
  value = data.discord_application_bot.this.username
}
