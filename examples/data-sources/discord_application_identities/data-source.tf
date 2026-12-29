# Use only with a consenting user. Sensitive inputs and results remain in state.
data "discord_application_identities" "player" {
  application_id = "123456789012345678"
  user_id        = "234567890123456789"
}
