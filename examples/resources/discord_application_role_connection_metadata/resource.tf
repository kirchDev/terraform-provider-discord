resource "discord_application" "this" {
  role_connections_verification_url = "https://example.org/linked-roles"
}

# Declare all criteria together. Destroying this resource clears the list.
# Keep keys stable when editing criteria. Removing a localization map clears
# the corresponding translations.
resource "discord_application_role_connection_metadata" "community" {
  application_id = discord_application.this.id

  records = [
    {
      key                       = "level"
      type                      = 2 # Integer greater than or equal to the requirement
      name                      = "Level"
      name_localizations        = { de = "Stufe" }
      description               = "Level reached in the community"
      description_localizations = { de = "In der Community erreichte Stufe" }
    },
    {
      key         = "verified"
      type        = 7 # Boolean equal to true
      name        = "Verified"
      description = "Has a verified account"
    }
  ]
}
