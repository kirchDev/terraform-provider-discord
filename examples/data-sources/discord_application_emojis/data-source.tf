data "discord_application" "this" {}

data "discord_application_emojis" "all" {
  application_id = data.discord_application.this.id
}

output "emoji_ids" {
  value = { for emoji in data.discord_application_emojis.all.emojis : emoji.name => emoji.id }
}
