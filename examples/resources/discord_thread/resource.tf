resource "discord_thread" "release_notes" {
  channel_id            = "456789012345678901"
  message_id            = "567890123456789012"
  name                  = "Release Notes"
  auto_archive_duration = 1440
  rate_limit_per_user   = 10
}

resource "discord_thread" "private" {
  channel_id = "456789012345678901"
  name       = "Review"
  type       = 12
  invitable  = false
}
