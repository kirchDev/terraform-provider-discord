resource "discord_lobby_member" "player" {
  lobby_id        = "123456789012345678"
  user_id         = "234567890123456789"
  additional_name = "Explorer"
  metadata = {
    team = "green"
  }
}
