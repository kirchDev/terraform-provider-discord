data "discord_guild_message_search" "pinned" {
  server_id    = "123456789012345678"
  channel_ids  = ["234567890123456789"]
  author_types = ["bot"]
  pinned       = true
  limit        = 10
}
