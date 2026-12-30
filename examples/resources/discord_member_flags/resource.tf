resource "discord_member_flags" "member" {
  server_id             = "123456789012345678"
  user_id               = "987654321098765432"
  bypasses_verification = false
}
