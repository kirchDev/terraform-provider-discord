# Move one occurrence of an existing weekly event back by an hour.
resource "discord_scheduled_event_exception" "late_meetup" {
  server_id                     = "123456789012345678"
  event_id                      = "234567890123456789"
  original_scheduled_start_time = "2030-07-08T18:00:00Z"
  scheduled_start_time          = "2030-07-08T19:00:00Z"
  scheduled_end_time            = "2030-07-08T21:00:00Z"
}
