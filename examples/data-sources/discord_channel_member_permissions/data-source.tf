data "discord_channel_member_permissions" "example" {
  channel_id = "123456789012345678"
  user_id    = "234567890123456789"
  implicit   = true
}
