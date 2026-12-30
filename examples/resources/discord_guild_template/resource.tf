resource "discord_guild_template" "starter" {
  server_id     = "123456789012345678"
  name          = "Community Starter"
  description   = "Baseline channels and roles for new communities."
  sync_revision = "1" # Change after reviewing updates to the source guild.
}
