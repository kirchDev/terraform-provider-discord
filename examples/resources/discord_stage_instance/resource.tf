# Start a live stage for an existing scheduled event in the same channel.
resource "discord_stage_instance" "town_hall" {
  channel_id               = "123456789012345678"
  topic                    = "Weekly Town Hall"
  privacy_level            = 2
  guild_scheduled_event_id = "234567890123456789"

  # Discord closes stages without speakers. With MENTION_EVERYONE, setting
  # this to true can notify @everyone again each time apply recreates it.
  send_start_notification = false
}
