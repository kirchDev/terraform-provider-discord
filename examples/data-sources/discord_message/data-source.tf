data "discord_message" "rules" {
  channel_id = "123456789012345678"
  message_id = "234567890123456789"
}

output "rules_are_pinned" {
  value = data.discord_message.rules.pinned
}
