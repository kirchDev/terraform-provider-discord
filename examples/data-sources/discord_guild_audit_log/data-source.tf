data "discord_guild_audit_log" "recent" {
  server_id = "123456789012345678"
  limit     = 10
}
