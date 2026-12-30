# Choose a future Monday and grant the bot CREATE_EVENTS.
resource "discord_scheduled_event" "meetup" {
  server_id            = "123456789012345678"
  name                 = "Community Meetup"
  description          = "Weekly hangout for members."
  entity_type          = 3
  scheduled_start_time = "2030-07-01T18:00:00Z"
  scheduled_end_time   = "2030-07-01T20:00:00Z"
  location             = "https://meet.example.com/community"

  # Import an existing series with server_id/event_id. Leave both recurrence
  # arguments out to preserve its schedule, even when changing its title.
  # To manage the schedule, supply the matching rule below.
  # Keep the reference dates above when Discord advances to a later Monday.
  # current_start_time and current_end_time expose the latest API times.
  recurrence_rule_json = jsonencode({
    start      = "2030-07-01T18:00:00Z"
    frequency  = 2
    interval   = 1
    by_weekday = [0] # Monday
  })

  # To keep just one occurrence, set the desired dates above,
  # remove recurrence_rule_json and set
  # clear_recurrence_rule = true

  # Omit status so Discord starts and ends the external event automatically.
}
