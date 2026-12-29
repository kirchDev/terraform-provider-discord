data "discord_messages" "window" {
  channel_id = "123456789012345678"
  before     = "234567890123456789"
  limit      = 10
}
