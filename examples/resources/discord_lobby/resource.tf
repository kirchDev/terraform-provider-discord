# Discord automatically removes this lobby after seven days with no connected clients.
resource "discord_lobby" "world" {
  application_id       = "123456789012345678"
  idle_timeout_seconds = 604800
  metadata = {
    topic = "World chat"
  }
}
