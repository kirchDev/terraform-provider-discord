# Fetch all pages of RSVPs for one occurrence, including available member data.
data "discord_scheduled_event_users" "meetup" {
  server_id    = "123456789012345678"
  event_id     = "234567890123456789"
  exception_id = "345678901234567890"
  with_member  = true
}
