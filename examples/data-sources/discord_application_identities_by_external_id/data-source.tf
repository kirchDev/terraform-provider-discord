# Use only with a consenting user. Sensitive inputs and results remain in state.
# A reverse lookup requires the exact external key.
data "discord_application_identities_by_external_id" "by_account" {
  application_id          = "123456789012345678"
  provider_type           = "NONE"
  provider_issued_user_id = "example-account"
}
