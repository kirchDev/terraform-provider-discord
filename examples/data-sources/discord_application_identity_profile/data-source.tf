# Use only with a consenting user. Sensitive inputs and results remain in state.
data "discord_application_identity_profile" "player" {
  application_id          = "123456789012345678"
  user_id                 = "234567890123456789"
  provider_issued_user_id = "example-account"

  # Only the named fields are stored. Omit these to check presence alone.
  primary_fields = ["rank_name"]
  dynamic_fields = ["season_score"]
}
