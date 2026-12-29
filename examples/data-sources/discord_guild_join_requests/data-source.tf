data "discord_guild_join_requests" "pending" {
  server_id = "123456789012345678"
  status    = "SUBMITTED"
  limit     = 10
}
