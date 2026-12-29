data "discord_message_reaction_users" "approved" {
  channel_id = "123456789012345678"
  message_id = "234567890123456789"
  emoji      = "✅"
  type       = 0
}
