# A fixed, declarative post in a forum (or media) channel — e.g. a pinned
# guidelines / info post that should always be at the top of the forum.
resource "discord_forum_post" "guidelines" {
  channel_id = "123456789012345678" # a discord_forum_channel id
  name       = "📌 Read me first"
  content    = "Welcome! Please read the guidelines before opening a post."
  pinned     = true
}

# A post with an attachment. The complete files list is managed together.
resource "discord_forum_post" "schedule" {
  channel_id             = "123456789012345678"
  name                   = "Meetup schedule"
  content                = "See the attached schedule."
  suppress_notifications = true

  files = [{
    filename    = "schedule.txt"
    data_uri    = "data:text/plain;base64,${base64encode("Saturdays at 10 UTC")}"
    description = "Weekly meeting time"
  }]
}
