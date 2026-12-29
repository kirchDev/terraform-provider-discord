data "discord_application" "this" {}

output "application_id" {
  value = data.discord_application.this.id
}

output "application_flags" {
  value = data.discord_application.this.flags_new
}

output "bot_id" {
  value = data.discord_application.this.bot_id
}
