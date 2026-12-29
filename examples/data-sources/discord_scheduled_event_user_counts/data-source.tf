data "discord_scheduled_event_user_counts" "meetup" {
  server_id     = "123456789012345678"
  event_id      = "234567890123456789"
  exception_ids = ["345678901234567890", "456789012345678901"]
}
