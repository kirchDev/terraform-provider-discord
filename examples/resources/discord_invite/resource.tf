resource "discord_invite" "welcome" {
  channel_id = "456789012345678901"
  max_age    = 86400 # 1 day, 0 = never expires
  max_uses   = 25    # 0 = unlimited
  temporary  = false
  unique     = true # Request a fresh code on creation. Import keeps the existing code.
}

# Only these users may join. Editing this nonempty list keeps the code.
# Omitting the list stops managing it. Revoke the invite to prevent all joins.
# Use either this complete list or discord_invite_target_user for a given code.
# The granted role must sit below the bot's highest role and needs Manage Roles.
resource "discord_invite" "minecraft" {
  channel_id      = "456789012345678901"
  max_age         = 0
  role_ids        = ["567890123456789012"]
  target_user_ids = ["678901234567890123", "789012345678901234"]
}

# A stream invite for a user already streaming in a voice channel.
resource "discord_invite" "stream" {
  channel_id     = "456789012345678902"
  target_type    = 1
  target_user_id = "678901234567890123"
}

# Open an application with Discord's EMBEDDED flag in a voice channel.
resource "discord_invite" "activity" {
  channel_id            = "456789012345678902"
  target_type           = 2
  target_application_id = "890123456789012345"
}
