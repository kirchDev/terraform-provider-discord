data "discord_application" "this" {}

data "discord_application_emoji" "logo" {
  application_id = data.discord_application.this.id
  emoji_id       = "345678901234567890"
}

output "emoji_name" {
  value = data.discord_application_emoji.logo.name
}
