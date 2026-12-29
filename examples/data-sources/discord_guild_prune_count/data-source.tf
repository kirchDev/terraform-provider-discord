data "discord_guild_prune_count" "inactive" {
  server_id     = "123456789012345678"
  days          = 14
  include_roles = ["234567890123456789"]
}
