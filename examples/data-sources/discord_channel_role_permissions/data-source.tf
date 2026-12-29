data "discord_channel_role_permissions" "example" {
  channel_id = "123456789012345678"
  role_id    = "234567890123456789"
  implicit   = true
}
